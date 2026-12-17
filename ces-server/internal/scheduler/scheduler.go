package scheduler

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/yujinping/ces/ces-server/internal/store"
)

var ErrBusy = errors.New("check already running for tool")

// ToolChecker performs one upstream check for a tool id.
type ToolChecker interface {
	CheckTool(ctx context.Context, toolID string) error
}

// Service coordinates checks of many tools: it never runs two checks for the
// same tool concurrently, and tracks in-flight checks so shutdown can wait for
// them.
type Service struct {
	Store   *store.Store
	Checker ToolChecker
	Now     func() time.Time

	mu       sync.Mutex
	inflight map[string]struct{}
	wg       sync.WaitGroup
}

func NewService(st *store.Store, chk ToolChecker) *Service {
	return &Service{
		Store:    st,
		Checker:  chk,
		Now:      func() time.Time { return time.Now().UTC() },
		inflight: map[string]struct{}{},
	}
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Service) tryStart(toolID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inflight == nil {
		s.inflight = map[string]struct{}{}
	}
	if _, busy := s.inflight[toolID]; busy {
		return false
	}
	s.inflight[toolID] = struct{}{}
	return true
}

func (s *Service) finish(toolID string) {
	s.mu.Lock()
	delete(s.inflight, toolID)
	s.mu.Unlock()
}

// CheckTool runs a single tool check, or returns ErrBusy if the same tool is
// already being checked.
func (s *Service) CheckTool(ctx context.Context, toolID string) error {
	if !s.tryStart(toolID) {
		return ErrBusy
	}
	defer s.finish(toolID)
	return s.Checker.CheckTool(ctx, toolID)
}

// CheckDue launches checks for every enabled tool that has an upstream source.
// Checks run concurrently per tool but never concurrently for the same tool.
func (s *Service) CheckDue(ctx context.Context) {
	tools, err := s.Store.ListTools(ctx, "")
	if err != nil {
		return
	}
	for _, tool := range tools {
		if !tool.Enabled || tool.Source.Type == "direct" || tool.Source.Type == "" {
			continue
		}
		id := tool.ID
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			_ = s.CheckTool(ctx, id)
		}()
	}
}

// ScanTimeouts marks sync runs older than timeout as timed out.
func (s *Service) ScanTimeouts(ctx context.Context, timeout time.Duration) (int64, error) {
	if timeout <= 0 {
		timeout = 30 * time.Minute
	}
	before := s.now().Add(-timeout).Format(time.RFC3339Nano)
	return s.Store.MarkTimedOutRuns(ctx, before)
}

// Wait blocks until all launched checks return.
func (s *Service) Wait() { s.wg.Wait() }

// Scheduler runs periodic upstream checks and timeout scans.
type Scheduler struct {
	Interval time.Duration
	Timeout  time.Duration
	Service  *Service
	// After is injectable for tests; defaults to time.After.
	After func(time.Duration) <-chan time.Time
}

func (s *Scheduler) Run(ctx context.Context) error {
	interval := s.Interval
	if interval <= 0 {
		interval = 6 * time.Hour
	}
	timeout := s.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Minute
	}
	after := s.After
	if after == nil {
		after = time.After
	}
	for {
		select {
		case <-ctx.Done():
			s.Service.Wait()
			return nil
		case <-after(interval):
			s.Service.CheckDue(ctx)
			_, _ = s.Service.ScanTimeouts(ctx, timeout)
		}
	}
}
