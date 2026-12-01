package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"log/slog"
	"testing"
	"time"
)

type sweepStub struct {
	counts []int
	calls  int
	before time.Time
	err    error
	wait   bool
}

func (s *sweepStub) SweepExpired(ctx context.Context, before time.Time, _ int) (int, error) {
	s.calls++
	if s.before.IsZero() {
		s.before = before
	} else if !s.before.Equal(before) {
		panic("截止时刻发生变化")
	}
	if s.wait {
		<-ctx.Done()
		return 0, ctx.Err()
	}
	if s.err != nil {
		return 0, s.err
	}
	return s.counts[s.calls-1], nil
}
func TestRobotSessionSweepFlags(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	opts := registerRobotSessionSweepFlags(fs)
	if err := fs.Parse([]string{"-robot-session-sweep", "-robot-session-sweep-batch-size=2", "-robot-session-sweep-max-batches=3", "-robot-session-sweep-timeout=2s"}); err != nil {
		t.Fatal(err)
	}
	if !opts.Enabled || opts.BatchSize != 2 || opts.MaxBatches != 3 || opts.Timeout != 2*time.Second {
		t.Fatalf("配置不匹配: %+v", opts)
	}
	opts.BatchSize = 0
	if opts.validate() == nil {
		t.Fatal("接受了无界批量")
	}
	opts.BatchSize = 2
	opts.Timeout = 16 * time.Minute
	if opts.validate() == nil {
		t.Fatal("接受了超长超时")
	}
}
func TestRobotSessionSweepBounded(t *testing.T) {
	opts := robotSessionSweepOptions{Enabled: true, BatchSize: 2, MaxBatches: 3, Timeout: time.Second}
	repo := &sweepStub{counts: []int{2, 2, 2}}
	deleted, batches, err := sweepRobotSessions(context.Background(), repo, opts)
	if err != nil || deleted != 6 || batches != 3 || repo.calls != 3 {
		t.Fatalf("deleted=%d batches=%d calls=%d err=%v", deleted, batches, repo.calls, err)
	}
	repo = &sweepStub{counts: []int{2, 0}}
	deleted, batches, err = sweepRobotSessions(context.Background(), repo, opts)
	if err != nil || deleted != 2 || batches != 2 {
		t.Fatalf("deleted=%d batches=%d err=%v", deleted, batches, err)
	}
}
func TestRobotSessionSweepFailureAndDeadline(t *testing.T) {
	opts := robotSessionSweepOptions{Enabled: true, BatchSize: 2, MaxBatches: 3, Timeout: time.Millisecond}
	failure := errors.New("数据库失败")
	_, _, err := sweepRobotSessions(context.Background(), &sweepStub{err: failure}, opts)
	if !errors.Is(err, failure) {
		t.Fatal(err)
	}
	_, _, err = sweepRobotSessions(context.Background(), &sweepStub{wait: true}, opts)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	repo := &sweepStub{}
	_, _, err = sweepRobotSessions(ctx, repo, opts)
	if !errors.Is(err, context.Canceled) || repo.calls != 0 {
		t.Fatalf("calls=%d err=%v", repo.calls, err)
	}
	if err := runRobotSessionSweep(context.Background(), nil, opts, slog.New(slog.NewTextHandler(io.Discard, nil))); err == nil {
		t.Fatal("接受了非持久化数据库")
	}
}
