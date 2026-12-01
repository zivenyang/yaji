package mirror

import (
	"context"
	"sync"
)

// flightGroup 是进程内单飞（singleflight）：同一缓存键的并发回源只执行一次，
// 避免缓存穿透时对 origin 形成请求放大。等待方共享领导者的结果。
type flightGroup struct {
	mu    sync.Mutex
	calls map[string]*flightCall
}

type flightCall struct {
	done chan struct{}
	val  any
	err  error
}

func newFlightGroup() *flightGroup { return &flightGroup{calls: map[string]*flightCall{}} }

// do 执行 fn；相同 key 的并发调用只执行一次。ctx 取消的等待方立即返回 ctx.Err()。
func (g *flightGroup) do(ctx context.Context, key string, fn func() (any, error)) (any, error) {
	g.mu.Lock()
	if call, ok := g.calls[key]; ok {
		g.mu.Unlock()
		select {
		case <-call.done:
			return call.val, call.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	call := &flightCall{done: make(chan struct{})}
	g.calls[key] = call
	g.mu.Unlock()

	call.val, call.err = fn()

	g.mu.Lock()
	delete(g.calls, key)
	g.mu.Unlock()
	close(call.done)
	return call.val, call.err
}
