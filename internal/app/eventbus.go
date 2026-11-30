package app

import (
	"sync"

	"audio-ui/internal/domain/valueobject"

	"github.com/wailsapp/wails/v3/pkg/application"
)

type wailsEventBus struct {
	mu                sync.Mutex
	app               *application.App
	pending           []valueobject.AgentEvent
	pendingRuns       []valueobject.RunEvent
	pendingWorkspace  []valueobject.WorkspaceChanged
	pendingMediaTasks []valueobject.MediaTaskEvent
	started           bool
}

func newWailsEventBus() *wailsEventBus {
	return &wailsEventBus{}
}

func (b *wailsEventBus) SetApp(app *application.App) {
	b.mu.Lock()
	b.app = app
	b.mu.Unlock()
}

func (b *wailsEventBus) Start() {
	for {
		b.mu.Lock()
		pending := b.pending
		pendingRuns := b.pendingRuns
		pendingWorkspace := b.pendingWorkspace
		pendingMediaTasks := b.pendingMediaTasks
		b.pending = nil
		b.pendingRuns = nil
		b.pendingWorkspace = nil
		b.pendingMediaTasks = nil
		if len(pending) == 0 && len(pendingRuns) == 0 && len(pendingWorkspace) == 0 && len(pendingMediaTasks) == 0 {
			b.started = true
			b.mu.Unlock()
			return
		}
		b.mu.Unlock()
		for _, event := range pending {
			b.emit(event)
		}
		for _, event := range pendingRuns {
			b.emitRun(event)
		}
		for _, event := range pendingWorkspace {
			b.emitWorkspace(event)
		}
		for _, event := range pendingMediaTasks {
			b.emitMediaTask(event)
		}
	}
}

func (b *wailsEventBus) Publish(event valueobject.AgentEvent) {
	b.mu.Lock()
	if b.app == nil || !b.started {
		b.pending = append(b.pending, event)
		if len(b.pending) > 1000 {
			b.pending = b.pending[len(b.pending)-1000:]
		}
		b.mu.Unlock()
		return
	}
	b.mu.Unlock()
	b.emit(event)
}

func (b *wailsEventBus) PublishRun(event valueobject.RunEvent) {
	b.mu.Lock()
	if b.app == nil || !b.started {
		b.pendingRuns = append(b.pendingRuns, event)
		if len(b.pendingRuns) > 1000 {
			b.pendingRuns = b.pendingRuns[len(b.pendingRuns)-1000:]
		}
		b.mu.Unlock()
		return
	}
	b.mu.Unlock()
	b.emitRun(event)
}

func (b *wailsEventBus) PublishWorkspace(event valueobject.WorkspaceChanged) {
	b.mu.Lock()
	if b.app == nil || !b.started {
		b.pendingWorkspace = append(b.pendingWorkspace, event)
		if len(b.pendingWorkspace) > 1000 {
			b.pendingWorkspace = b.pendingWorkspace[len(b.pendingWorkspace)-1000:]
		}
		b.mu.Unlock()
		return
	}
	b.mu.Unlock()
	b.emitWorkspace(event)
}

func (b *wailsEventBus) PublishMediaTask(event valueobject.MediaTaskEvent) {
	b.mu.Lock()
	if b.app == nil || !b.started {
		b.pendingMediaTasks = append(b.pendingMediaTasks, event)
		if len(b.pendingMediaTasks) > 1000 {
			b.pendingMediaTasks = b.pendingMediaTasks[len(b.pendingMediaTasks)-1000:]
		}
		b.mu.Unlock()
		return
	}
	b.mu.Unlock()
	b.emitMediaTask(event)
}

func (b *wailsEventBus) emit(event valueobject.AgentEvent) {
	b.mu.Lock()
	app := b.app
	b.mu.Unlock()
	if app == nil {
		return
	}
	name := "agent:" + string(event.Type)
	app.Event.Emit(name, event)
}

func (b *wailsEventBus) emitRun(event valueobject.RunEvent) {
	b.mu.Lock()
	app := b.app
	b.mu.Unlock()
	if app == nil {
		return
	}
	app.Event.Emit("run:"+string(event.Type), event)
}

func (b *wailsEventBus) emitWorkspace(event valueobject.WorkspaceChanged) {
	b.mu.Lock()
	app := b.app
	b.mu.Unlock()
	if app == nil {
		return
	}
	app.Event.Emit("workspace:changed", event)
}

func (b *wailsEventBus) emitMediaTask(event valueobject.MediaTaskEvent) {
	b.mu.Lock()
	app := b.app
	b.mu.Unlock()
	if app == nil {
		return
	}
	app.Event.Emit("mediagen:task", event)
}
