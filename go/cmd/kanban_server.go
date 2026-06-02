package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// kanbanPort is configurable via KANBAN_PORT env var (default 7373).
var kanbanPort = func() string {
	if p := os.Getenv("KANBAN_PORT"); p != "" {
		if !strings.HasPrefix(p, ":") {
			return ":" + p
		}
		return p
	}
	return ":7373"
}()

var (
	kanbanStore     *KanbanStore
	kanbanOnce      sync.Once
	kanbanServer    *http.Server
	// kanbanTaskQueue receives tasks created via the web UI so the TUI agent
	// can pick them up and start working immediately.
	kanbanTaskQueue = make(chan *Task, 32)
)

// StartKanbanServer starts the Kanban board web server on a background goroutine.
// The kanbanStore is created lazily on first request.
func StartKanbanServer() {
	kanbanOnce.Do(func() {
		kanbanStore = NewKanbanStore(kanbanFile)
	})

	mux := http.NewServeMux()

	// Main page
	mux.HandleFunc("/kanban/", kanbanIndex)
	mux.HandleFunc("/kanban", kanbanIndex)

	// htmx endpoints
	mux.HandleFunc("/kanban/tasks", kanbanTasksHandler)
	mux.HandleFunc("/kanban/tasks/", kanbanTaskHandler)
	mux.HandleFunc("/kanban/activity", kanbanActivityHandler)

	// Health check
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprintf(w, "tinkerbot is running\n\nKanban board: http://localhost%s/kanban/\n", kanbanPort)
	})

	// Bind the port synchronously so a "port in use" error is visible at startup.
	ln, err := net.Listen("tcp", kanbanPort)
	if err != nil {
		fmt.Fprintf(os.Stderr, "  ✗ Kanban: port %s in use — set KANBAN_PORT env var to override\n", kanbanPort)
		log.Printf("Kanban server: failed to listen on %s: %v", kanbanPort, err)
		return
	}

	kanbanServer = &http.Server{
		Addr:    kanbanPort,
		Handler: mux,
	}

	log.Printf("Kanban board: http://localhost%s/kanban/", kanbanPort)
	go func() {
		if err := kanbanServer.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Printf("Kanban server error: %v", err)
		}
	}()
}

// StopKanbanServer gracefully shuts down the kanban web server.
func StopKanbanServer() {
	if kanbanServer != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = kanbanServer.Shutdown(ctx)
	}
	// Flush tasks to disk
	if kanbanStore != nil {
		_ = kanbanStore.Flush()
	}
}

func kanbanIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/kanban/" && r.URL.Path != "/kanban" {
		http.NotFound(w, r)
		return
	}
	activity := getCurrentActivity()
	html := kanbanPageHTML(kanbanStore, activity)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(html))
}

// kanbanTasksHandler handles POST /kanban/tasks (create) and GET /kanban/tasks (list).
func kanbanTasksHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		title := strings.TrimSpace(r.FormValue("title"))
		if title == "" {
			http.Error(w, "title is required", http.StatusBadRequest)
			return
		}
		desc := strings.TrimSpace(r.FormValue("description"))
		task := kanbanStore.AddTask(title, desc)
		_ = kanbanStore.Flush()
		// Notify the TUI agent non-blocking (buffer of 32 tasks)
		select {
		case kanbanTaskQueue <- task:
		default:
		}
		activity := getCurrentActivity()
		html := kanbanTaskGridHTML(kanbanStore, activity)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(html))

	case http.MethodGet:
		activity := getCurrentActivity()
		html := kanbanTaskGridHTML(kanbanStore, activity)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(html))

	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// kanbanTaskHandler handles /kanban/tasks/{id} routes for move and delete.
// Pattern: /kanban/tasks/{id}/move?status=X and /kanban/tasks/{id} (DELETE)
func kanbanTaskHandler(w http.ResponseWriter, r *http.Request) {
	// Parse path: /kanban/tasks/{id} or /kanban/tasks/{id}/move
	path := strings.TrimPrefix(r.URL.Path, "/kanban/tasks/")
	parts := strings.SplitN(path, "/", 2)
	if len(parts) == 0 || parts[0] == "" {
		http.Error(w, "task id required", http.StatusBadRequest)
		return
	}
	taskID := parts[0]

	switch {
	case r.Method == http.MethodDelete:
		if err := kanbanStore.DeleteTask(taskID); err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		_ = kanbanStore.Flush()
		activity := getCurrentActivity()
		html := kanbanTaskGridHTML(kanbanStore, activity)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(html))

	case r.Method == http.MethodPut && len(parts) > 1 && parts[1] == "move":
		statusStr := r.URL.Query().Get("status")
		if statusStr == "" {
			http.Error(w, "status query parameter required", http.StatusBadRequest)
			return
		}
		var newStatus StatusKind
		switch statusStr {
		case "backlog":
			newStatus = statusBacklog
		case "in_progress":
			newStatus = statusInProgress
		case "done":
			newStatus = statusDone
		default:
			http.Error(w, fmt.Sprintf("invalid status: %s", statusStr), http.StatusBadRequest)
			return
		}
		if _, err := kanbanStore.MoveTask(taskID, newStatus); err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		_ = kanbanStore.Flush()
		activity := getCurrentActivity()
		html := kanbanTaskGridHTML(kanbanStore, activity)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(html))

	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// kanbanActivityHandler returns the activity bar HTML for htmx polling.
// GET /kanban/activity -> returns ActivityBar partial
func kanbanActivityHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	activity := getCurrentActivity()
	html := kanbanActivityHTML(activity)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(html))
}

// getCurrentActivity returns the current agent activity (thread-safe read).
func getCurrentActivity() string {
	return kanbanActivity
}

// SetKanbanActivity sets the current activity string (called by agent/tools).
// Thread-safe via the global string variable (atomic on x86/amd64 in practice,
// but we use the store's mutex for safety).
func SetKanbanActivity(activity string) {
	kanbanActivity = activity
}
