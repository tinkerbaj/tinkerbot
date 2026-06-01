package main

import (
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"time"
)

const kanbanFile = "kanban_tasks.json"

// StatusKind represents a column on the Kanban board.
// Using a named string type to avoid collision with templ's built-in "status" name.
type StatusKind string

const (
	statusBacklog    StatusKind = "backlog"
	statusInProgress StatusKind = "in_progress"
	statusDone       StatusKind = "done"
)

// Comment is a note added to a task (by the agent or a human).
type Comment struct {
	Author    string    `json:"author"` // "agent" or "user"
	Content   string    `json:"content"`
	CreatedAt time.Time `json:"created_at"`
}

// Task is a single Kanban card.
type Task struct {
	ID          string     `json:"id"`
	Title       string     `json:"title"`
	Description string     `json:"description"`
	Status      StatusKind `json:"status"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	Comments    []Comment  `json:"comments,omitempty"`
}

// KanbanStore is a thread-safe in-memory store with JSON file persistence.
type KanbanStore struct {
	mu       sync.RWMutex
	tasks    map[string]*Task
	nextID   int
	filePath string
	dirty    bool
}

// NewKanbanStore loads existing tasks from disk or creates an empty store.
func NewKanbanStore(path string) *KanbanStore {
	s := &KanbanStore{
		tasks:    make(map[string]*Task),
		filePath: path,
	}
	s.load()
	return s
}

func (s *KanbanStore) load() {
	data, err := os.ReadFile(s.filePath)
	if err != nil {
		return
	}
	var raw []*Task
	if err := json.Unmarshal(data, &raw); err != nil {
		return
	}
	for _, t := range raw {
		if t.ID == "" {
			t.ID = fmt.Sprintf("task-%d", s.nextID)
		}
		s.tasks[t.ID] = t
		idNum := 0
		if _, err := fmt.Sscanf(t.ID, "task-%d", &idNum); err == nil && idNum >= s.nextID {
			s.nextID = idNum + 1
		}
	}
}

func (s *KanbanStore) save() error {
	s.mu.RLock()
	list := make([]*Task, 0, len(s.tasks))
	for _, t := range s.tasks {
		list = append(list, t)
	}
	s.mu.RUnlock()
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.filePath, data, 0o644)
}

// AddComment appends a comment to an existing task.
func (s *KanbanStore) AddComment(id, author, content string) (*Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[id]
	if !ok {
		return nil, fmt.Errorf("task %s not found", id)
	}
	t.Comments = append(t.Comments, Comment{
		Author:    author,
		Content:   content,
		CreatedAt: time.Now(),
	})
	t.UpdatedAt = time.Now()
	s.dirty = true
	return t, nil
}

// Flush writes pending changes to disk immediately.
func (s *KanbanStore) Flush() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.dirty {
		return nil
	}
	list := make([]*Task, 0, len(s.tasks))
	for _, t := range s.tasks {
		list = append(list, t)
	}
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	s.dirty = false
	return os.WriteFile(s.filePath, data, 0o644)
}

// AddTask creates a new task in the backlog.
func (s *KanbanStore) AddTask(title, description string) *Task {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := fmt.Sprintf("task-%d", s.nextID)
	s.nextID++
	t := &Task{
		ID:          id,
		Title:       title,
		Description: description,
		Status:      statusBacklog,
		CreatedAt:   time.Now(),
		UpdatedAt:   time.Now(),
	}
	s.tasks[id] = t
	s.dirty = true
	return t
}

// MoveTask changes a task's status column.
func (s *KanbanStore) MoveTask(id string, status StatusKind) (*Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[id]
	if !ok {
		return nil, fmt.Errorf("task %s not found", id)
	}
	switch status {
	case statusBacklog, statusInProgress, statusDone:
	default:
		return nil, fmt.Errorf("invalid status: %s", status)
	}
	t.Status = status
	t.UpdatedAt = time.Now()
	s.dirty = true
	return t, nil
}

// DeleteTask removes a task.
func (s *KanbanStore) DeleteTask(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.tasks[id]; !ok {
		return fmt.Errorf("task %s not found", id)
	}
	delete(s.tasks, id)
	s.dirty = true
	return nil
}

// GetTask returns a single task.
func (s *KanbanStore) GetTask(id string) (*Task, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	t, ok := s.tasks[id]
	return t, ok
}

// ListTasks returns all tasks, optionally filtered by status.
func (s *KanbanStore) ListTasks(status ...StatusKind) []*Task {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []*Task
	for _, t := range s.tasks {
		if len(status) == 0 {
			out = append(out, t)
		} else {
			for _, s := range status {
				if t.Status == s {
					out = append(out, t)
				}
			}
		}
	}
	// Sort by created date ascending
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[i].CreatedAt.After(out[j].CreatedAt) {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

// Stats returns counts for each column.
func (s *KanbanStore) Stats() (backlog, inProgress, done int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, t := range s.tasks {
		switch t.Status {
		case statusBacklog:
			backlog++
		case statusInProgress:
			inProgress++
		case statusDone:
			done++
		}
	}
	return
}

// ── Shared current activity tracking ──────────────────────────────────────

var kanbanActivity string
