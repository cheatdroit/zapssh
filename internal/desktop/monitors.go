package desktop

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/cheatdroit/zapssh/internal/app"
	"github.com/cheatdroit/zapssh/internal/monitor"
)

// Monitors tell the page how busy servers are.
type Monitors struct {
	watch   func(ctx context.Context, name string, show func(monitor.Stats)) error
	ctx     context.Context
	cancel  context.CancelFunc
	running sync.WaitGroup
}

// NewMonitors watches no server yet.
func NewMonitors() *Monitors {
	ctx, cancel := context.WithCancel(context.Background())
	return &Monitors{watch: app.Live{}.Watch, ctx: ctx, cancel: cancel}
}

// Serve watches the server that the first frame names, until the page closes
// the connection. It ends by itself if the server can't be watched. Why does
// not matter to the user, who did not ask for it.
func (m *Monitors) Serve(conn Conn) {
	defer conn.Close()
	name, err := conn.Receive()
	if err != nil || m.ctx.Err() != nil {
		return
	}
	m.running.Add(1)
	defer m.running.Done()
	ctx, cancel := context.WithCancel(m.ctx)
	defer cancel()
	go func() {
		defer cancel()
		for {
			if _, err := conn.Receive(); err != nil {
				return
			}
		}
	}()
	_ = m.watch(ctx, string(name), func(s monitor.Stats) {
		if b, err := json.Marshal(s); err == nil {
			_ = conn.Send(b)
		}
	})
}

// Close ends every connection and gives them a moment to clean up.
func (m *Monitors) Close() {
	m.cancel()
	waitBriefly(&m.running)
}

func waitBriefly(g *sync.WaitGroup) {
	done := make(chan struct{})
	go func() { g.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
}
