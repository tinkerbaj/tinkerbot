package main

import (
	"fmt"
	"strings"
	"time"
)

// svgIcon returns a Lucide-style inline SVG element.
// The optional size argument sets width/height in pixels (default: 14).
func svgIcon(paths string, size ...int) string {
	sz := 14
	if len(size) > 0 && size[0] > 0 {
		sz = size[0]
	}
	return fmt.Sprintf(
		`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" style="display:inline-block;vertical-align:-2px;flex-shrink:0">%s</svg>`,
		sz, sz, paths,
	)
}

// Lucide icon SVG path data (MIT-licensed, https://lucide.dev).
const (
	icoTrash       = `<path d="M3 6h18"/><path d="M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6"/><path d="M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2"/><line x1="10" x2="10" y1="11" y2="17"/><line x1="14" x2="14" y1="11" y2="17"/>`
	icoPlay        = `<polygon points="6 3 20 12 6 21 6 3"/>`
	icoCheck       = `<path d="M20 6 9 17l-5-5"/>`
	icoArrowLeft   = `<path d="M19 12H5"/><path d="m12 19-7-7 7-7"/>`
	icoRotateCcw   = `<path d="M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8"/><path d="M3 3v5h5"/>`
	icoPlus        = `<path d="M5 12h14"/><path d="M12 5v14"/>`
	icoBot         = `<path d="M12 8V4H8"/><rect width="16" height="12" x="4" y="8" rx="2"/><path d="M2 14h2"/><path d="M20 14h2"/><path d="M15 13v2"/><path d="M9 13v2"/>`
	icoUser        = `<path d="M19 21v-2a4 4 0 0 0-4-4H9a4 4 0 0 0-4 4v2"/><circle cx="12" cy="7" r="4"/>`
	icoZap         = `<path d="M4 14a1 1 0 0 1-.78-1.63l9.9-10.2a.5.5 0 0 1 .86.46l-1.92 6.02A1 1 0 0 0 13 10h7a1 1 0 0 1 .78 1.63l-9.9 10.2a.5.5 0 0 1-.86-.46l1.92-6.02A1 1 0 0 0 11 14z"/>`
	icoInbox       = `<polyline points="22 12 16 12 14 15 10 15 8 12 2 12"/><path d="M5.45 5.11 2 12v6a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-6l-3.45-6.89A2 2 0 0 0 16.76 4H7.24a2 2 0 0 0-1.79 1.11z"/>`
	icoCheckCircle = `<path d="M22 11.08V12a10 10 0 1 1-5.93-9.14"/><path d="m9 11 3 3L22 4"/>`
	icoMoon        = `<path d="M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9Z"/>`
	icoKanban      = `<path d="M6 5v11"/><path d="M12 5v6"/><path d="M18 5v14"/>`
	icoActivity    = `<path d="M22 12h-2.48a2 2 0 0 0-1.93 1.46l-2.35 8.36a.25.25 0 0 1-.48 0L9.24 2.18a.25.25 0 0 0-.48 0l-2.35 8.36A2 2 0 0 1 4.49 12H2"/>`
)

// colMeta bundles visual metadata for each Kanban status column.
type colMeta struct {
	title  string
	icon   string
	color  string // CSS color value
}

var columnMeta = map[StatusKind]colMeta{
	statusBacklog:    {title: "Backlog", icon: icoInbox, color: "#9CA3AF"},
	statusInProgress: {title: "In Progress", icon: icoZap, color: "hsl(45 96% 56%)"},
	statusDone:       {title: "Done", icon: icoCheckCircle, color: "hsl(158 64% 52%)"},
}

// kanbanPageHTML generates the full Kanban board HTML page.
func kanbanPageHTML(store *KanbanStore, activity string) string {
	blTasks := store.ListTasks(statusBacklog)
	ipTasks := store.ListTasks(statusInProgress)
	dnTasks := store.ListTasks(statusDone)
	bCnt, ipCnt, dCnt := len(blTasks), len(ipTasks), len(dnTasks)

	css := `:root{--p:0 72% 51%;--b1:0 0% 7%;--b2:0 0% 11%;--b3:0 0% 15%;--su:158 64% 52%}
.kanban-column{min-height:60vh}
.task-card{transition:transform 0.15s ease,box-shadow 0.15s ease}
.task-card:hover{transform:translateY(-2px);box-shadow:0 8px 25px rgba(255,107,107,0.12)}
.glow-header{text-shadow:0 0 40px rgba(255,107,107,0.3)}
.bg-kanban{background:radial-gradient(ellipse at top,rgba(255,107,107,0.05) 0%,transparent 70%)}
@keyframes pulse-opacity{0%,100%{opacity:1}50%{opacity:0.4}}
.activity-pulse{animation:pulse-opacity 2s ease-in-out infinite}
.btn svg{pointer-events:none}
.btn{gap:0.35rem}`

	return fmt.Sprintf(`<!DOCTYPE html>
<html lang="en" data-theme="dark">
<head><meta charset="UTF-8"/><meta name="viewport" content="width=device-width,initial-scale=1.0"/>
<title>tinkerbaj &middot; Kanban</title>
<link href="https://cdn.jsdelivr.net/npm/daisyui@4.12.14/dist/full.min.css" rel="stylesheet"/>
<script src="https://cdn.tailwindcss.com"></script>
<script src="https://unpkg.com/htmx.org@2.0.4/dist/htmx.min.js"></script>
<style>%s</style></head>
<body class="min-h-screen bg-kanban text-base-content">
<div class="container mx-auto px-4 py-6 max-w-7xl">

<div class="flex items-center justify-between mb-8">
  <div class="flex items-center gap-3">
    <span style="color:hsl(var(--p))">%s</span>
    <span class="text-2xl font-black tracking-tight glow-header" style="color:hsl(var(--p))">tinkerbaj</span>
    <span class="text-lg font-light opacity-40">&middot; Kanban</span>
    <span class="badge badge-outline badge-xs opacity-40 ml-1">v1</span>
  </div>
  <div class="flex items-center gap-4">
    <div class="flex gap-2 text-xs">
      <span class="badge badge-ghost badge-sm gap-1 opacity-60">%s <span id="cnt-bl">%d</span></span>
      <span class="badge badge-ghost badge-sm gap-1" style="color:hsl(45 96%% 56%%)">%s <span id="cnt-ip">%d</span></span>
      <span class="badge badge-ghost badge-sm gap-1" style="color:hsl(var(--su))">%s <span id="cnt-dn">%d</span></span>
    </div>
    <button class="btn btn-sm" style="background:hsl(var(--p));color:white;border:none"
      onclick="document.getElementById('add-modal').showModal()">
      %s New Task
    </button>
  </div>
</div>

<div id="activity-bar" class="mb-6" hx-get="/kanban/activity" hx-trigger="every 5s" hx-swap="innerHTML">%s</div>

<div class="grid grid-cols-1 md:grid-cols-3 gap-6" id="task-grid">%s%s%s</div>

</div>

<dialog id="add-modal" class="modal">
  <div class="modal-box max-w-md" style="background:hsl(var(--b2));border:1px solid hsl(var(--b3))">
    <form hx-post="/kanban/tasks" hx-target="#task-grid" hx-swap="outerHTML"
      hx-on::after-request="this.reset();document.getElementById('add-modal').close()">
      <div class="flex items-center gap-2 mb-5">
        <span style="color:hsl(var(--p))">%s</span>
        <h3 class="text-lg font-bold" style="color:hsl(var(--p))">New Task</h3>
      </div>
      <div class="form-control mb-4">
        <label class="label pb-1"><span class="label-text font-medium">Title</span></label>
        <input type="text" name="title" required class="input input-bordered w-full"
          placeholder="What needs to be done?" style="background:hsl(var(--b3));border-color:hsl(var(--b3))"/>
      </div>
      <div class="form-control mb-6">
        <label class="label pb-1"><span class="label-text font-medium">Description</span></label>
        <textarea name="description" rows="3" class="textarea textarea-bordered w-full"
          placeholder="Optional details&hellip;" style="background:hsl(var(--b3));border-color:hsl(var(--b3))"></textarea>
      </div>
      <div class="modal-action">
        <button type="button" class="btn btn-ghost btn-sm"
          onclick="document.getElementById('add-modal').close()">Cancel</button>
        <button type="submit" class="btn btn-sm" style="background:hsl(var(--p));color:white;border:none">
          %s Create
        </button>
      </div>
    </form>
  </div>
  <form method="dialog" class="modal-backdrop"><button>close</button></form>
</dialog>

<div class="text-center mt-12 pb-6 text-xs opacity-25">
  tinkerbaj &middot; Kanban &middot; auto-saved to <code>kanban_tasks.json</code>
</div>
</body></html>`,
		css,
		svgIcon(icoKanban, 26),
		svgIcon(icoInbox, 12), bCnt,
		svgIcon(icoZap, 12), ipCnt,
		svgIcon(icoCheckCircle, 12), dCnt,
		svgIcon(icoPlus),
		kanbanActivityHTML(activity),
		kanbanColumnHTML(statusBacklog, blTasks),
		kanbanColumnHTML(statusInProgress, ipTasks),
		kanbanColumnHTML(statusDone, dnTasks),
		svgIcon(icoPlus, 18),
		svgIcon(icoPlus),
	)
}

func kanbanActivityHTML(activity string) string {
	base := `<div class="flex items-center gap-3 px-4 py-3 rounded-xl" style="background:hsl(var(--b3));border:1px solid color-mix(in srgb,hsl(var(--p)) 20%,transparent)">`
	if activity == "" {
		return base +
			`<span class="opacity-40" style="color:#6B7280">` + svgIcon(icoMoon) + `</span>` +
			`<span class="text-sm opacity-40">Idle &mdash; waiting for tasks</span></div>`
	}
	return base +
		`<span class="activity-pulse" style="color:hsl(var(--p))">` + svgIcon(icoActivity) + `</span>` +
		`<span class="text-sm font-medium">` + htmlEsc(activity) + `</span></div>`
}

func kanbanColumnHTML(status StatusKind, tasks []*Task) string {
	meta := columnMeta[status]

	var cards strings.Builder
	if len(tasks) == 0 {
		cards.WriteString(`<div class="flex flex-col items-center justify-center py-14 opacity-25">`)
		cards.WriteString(`<span style="color:` + meta.color + `">` + svgIcon(meta.icon, 32) + `</span>`)
		cards.WriteString(`<p class="text-sm mt-3">No tasks yet</p>`)
		cards.WriteString(`</div>`)
	} else {
		for _, t := range tasks {
			cards.WriteString(taskCardHTML(t))
		}
	}

	colIcon := `<span style="color:` + meta.color + `">` + svgIcon(meta.icon, 16) + `</span>`

	return fmt.Sprintf(`<div class="flex flex-col">
<div class="flex items-center justify-between mb-3 px-1">
  <h2 class="text-sm font-bold flex items-center gap-2 uppercase tracking-wider opacity-70">
    %s <span>%s</span>
  </h2>
  <span class="badge badge-sm font-mono" style="background:hsl(var(--b3));min-width:1.6rem">%d</span>
</div>
<div class="kanban-column rounded-xl p-3 space-y-3" style="background:hsl(var(--b2));border:1px solid hsl(var(--b3) / 0.6)">%s</div>
</div>`, colIcon, meta.title, len(tasks), cards.String())
}

func taskCardHTML(t *Task) string {
	desc := ""
	if t.Description != "" {
		desc = fmt.Sprintf(`<p class="text-xs opacity-55 mt-1 leading-relaxed">%s</p>`, htmlEsc(t.Description))
	}

	id := t.ID
	title := htmlEsc(t.Title)
	var buttons strings.Builder

	switch t.Status {
	case statusBacklog:
		buttons.WriteString(fmt.Sprintf(
			`<button hx-put="/kanban/tasks/%s/move?status=in_progress" hx-target="#task-grid" hx-swap="outerHTML"`+
				` class="btn btn-xs flex-1" style="background:hsl(45 96%% 56%% / 0.15);color:hsl(45 96%% 56%%);border:1px solid hsl(45 96%% 56%% / 0.3)">%s Start</button>`,
			id, svgIcon(icoPlay)))
	case statusInProgress:
		buttons.WriteString(fmt.Sprintf(
			`<button hx-put="/kanban/tasks/%[1]s/move?status=backlog" hx-target="#task-grid" hx-swap="outerHTML"`+
				` class="btn btn-xs flex-1" style="background:hsl(0 0%% 50%% / 0.1);color:hsl(0 0%% 65%%);border:1px solid hsl(0 0%% 50%% / 0.2)">%[2]s Backlog</button>`+
				`<button hx-put="/kanban/tasks/%[1]s/move?status=done" hx-target="#task-grid" hx-swap="outerHTML"`+
				` class="btn btn-xs flex-1" style="background:hsl(var(--su) / 0.15);color:hsl(var(--su));border:1px solid hsl(var(--su) / 0.3)">%[3]s Done</button>`,
			id, svgIcon(icoArrowLeft), svgIcon(icoCheck)))
	case statusDone:
		buttons.WriteString(fmt.Sprintf(
			`<button hx-put="/kanban/tasks/%s/move?status=in_progress" hx-target="#task-grid" hx-swap="outerHTML"`+
				` class="btn btn-xs flex-1" style="background:hsl(45 96%% 56%% / 0.1);color:hsl(45 96%% 56%%);border:1px solid hsl(45 96%% 56%% / 0.2)">%s Reopen</button>`+
				`<span class="text-xs opacity-35 ml-auto self-center">%s</span>`,
			id, svgIcon(icoRotateCcw), timeAgo(t.UpdatedAt)))
	}

	comments := ""
	if len(t.Comments) > 0 {
		var cb strings.Builder
		cb.WriteString(`<div class="mt-3 pt-2 space-y-2" style="border-top:1px solid hsl(var(--b3))">`)
		cb.WriteString(`<p class="text-xs font-semibold opacity-35 uppercase tracking-wide">Notes</p>`)
		for _, c := range t.Comments {
			authorIcon := svgIcon(icoBot)
			if c.Author == "user" {
				authorIcon = svgIcon(icoUser)
			}
			cb.WriteString(fmt.Sprintf(
				`<div class="rounded-md p-2 text-xs" style="background:hsl(var(--b2));border:1px solid hsl(var(--b3) / 0.5)">
<div class="flex items-center gap-1 mb-1 opacity-45"><span>%s</span><span>%s</span><span class="ml-auto">%s</span></div>
<p class="opacity-75 whitespace-pre-wrap leading-relaxed">%s</p></div>`,
				authorIcon, c.Author, timeAgo(c.CreatedAt), htmlEsc(c.Content),
			))
		}
		cb.WriteString(`</div>`)
		comments = cb.String()
	}

	trashBtn := fmt.Sprintf(
		`<button hx-delete="/kanban/tasks/%s" hx-target="#task-grid" hx-swap="outerHTML"`+
			` class="btn btn-ghost btn-xs text-error opacity-30 hover:opacity-80" title="Delete task">%s</button>`,
		id, svgIcon(icoTrash))

	return fmt.Sprintf(
		`<div class="task-card rounded-lg p-4" style="background:hsl(var(--b1));border:1px solid hsl(var(--b3))" id="task-%[1]s">
<div class="flex items-start justify-between gap-2">
  <div class="flex-1 min-w-0">
    <h3 class="font-semibold text-sm leading-snug">%[2]s</h3>%[3]s
  </div>
  %[6]s
</div>
%[5]s
<div class="flex items-center gap-2 mt-3 pt-2" style="border-top:1px solid hsl(var(--b3) / 0.7)">%[4]s</div>
</div>`,
		id, title, desc, buttons.String(), comments, trashBtn)
}

// kanbanTaskGridHTML renders only the task grid for htmx partial swaps.
func kanbanTaskGridHTML(store *KanbanStore, activity string) string {
	blTasks := store.ListTasks(statusBacklog)
	ipTasks := store.ListTasks(statusInProgress)
	dnTasks := store.ListTasks(statusDone)
	bCnt, ipCnt, dCnt := len(blTasks), len(ipTasks), len(dnTasks)

	return fmt.Sprintf(
		`<div id="task-grid">
<div class="flex gap-2 mb-4 text-xs">
  <span class="badge badge-ghost badge-sm gap-1 opacity-60">%s <span id="cnt-bl">%d</span></span>
  <span class="badge badge-ghost badge-sm gap-1" style="color:hsl(45 96%% 56%%)">%s <span id="cnt-ip">%d</span></span>
  <span class="badge badge-ghost badge-sm gap-1" style="color:hsl(158 64%% 52%%)">%s <span id="cnt-dn">%d</span></span>
</div>
%s
<div class="grid grid-cols-1 md:grid-cols-3 gap-6 mt-4">%s%s%s</div>
</div>`,
		svgIcon(icoInbox, 12), bCnt,
		svgIcon(icoZap, 12), ipCnt,
		svgIcon(icoCheckCircle, 12), dCnt,
		kanbanActivityHTML(activity),
		kanbanColumnHTML(statusBacklog, blTasks),
		kanbanColumnHTML(statusInProgress, ipTasks),
		kanbanColumnHTML(statusDone, dnTasks),
	)
}

func htmlEsc(s string) string {
	var result []byte
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '&':
			result = append(result, "&amp;"...)
		case '<':
			result = append(result, "&lt;"...)
		case '>':
			result = append(result, "&gt;"...)
		case '"':
			result = append(result, "&quot;"...)
		case '\'':
			result = append(result, "&#39;"...)
		default:
			result = append(result, s[i])
		}
	}
	return string(result)
}

func timeAgo(tm time.Time) string {
	d := time.Since(tm)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}
