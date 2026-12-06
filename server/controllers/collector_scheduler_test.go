package controllers

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestCollectorLoopFollowsLeadership(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var leader atomic.Bool
	var active atomic.Int32
	decisions := make(chan bool, 16)
	started := make(chan context.Context, 2)
	finished := make(chan struct{}, 2)
	ticks := make(chan time.Time)
	checks := make(chan time.Time)
	done := make(chan struct{})
	go func() {
		defer close(done)
		runCollectorLoop(ctx, func() bool {
			v := leader.Load()
			decisions <- v
			return v
		}, ticks, checks, func(cycleCtx context.Context) {
			if active.Add(1) != 1 {
				t.Error("collection cycles overlapped")
			}
			started <- cycleCtx
			<-cycleCtx.Done()
			active.Add(-1)
			finished <- struct{}{}
		})
	}()
	deadline := time.After(3 * time.Second)
	send := func(ch chan time.Time) {
		t.Helper()
		select {
		case ch <- time.Now():
		case <-deadline:
			t.Fatal("scheduler did not accept a tick")
		}
	}
	waitDecision := func(want bool) {
		t.Helper()
		select {
		case got := <-decisions:
			if got != want {
				t.Fatalf("leadership = %v, want %v", got, want)
			}
		case <-deadline:
			t.Fatal("scheduler did not check leadership")
		}
	}

	send(ticks)
	waitDecision(false)
	select {
	case <-started:
		t.Fatal("follower started a collection cycle")
	default:
	}
	leader.Store(true)
	send(ticks)
	waitDecision(true)
	var first context.Context
	select {
	case first = <-started:
	case <-deadline:
		t.Fatal("promoted follower did not start collecting")
	}
	// A second interval cannot overlap the cycle already running.
	send(ticks)
	leader.Store(false)
	send(checks)
	waitDecision(false)
	select {
	case <-first.Done():
	case <-deadline:
		t.Fatal("demotion did not cancel active collection")
	}
	select {
	case <-finished:
	case <-deadline:
		t.Fatal("canceled collection did not finish")
	}
	leader.Store(true)
	// Give the event loop intervals until it has observed completion and can
	// start again; there is no wall-clock sleep or production ticker involved.
	var second context.Context
resume:
	for {
		select {
		case second = <-started:
			break resume
		case ticks <- time.Now():
		case <-deadline:
			t.Fatal("re-elected node did not resume collection")
		}
	}
	cancel()
	select {
	case <-done:
	case <-deadline:
		t.Fatal("scheduler did not stop on shutdown")
	}
	select {
	case <-second.Done():
	case <-deadline:
		t.Fatal("shutdown did not cancel active collection")
	}
}

func TestCollectorLoopCanceledBeforeStart(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	ticks := make(chan time.Time, 1)
	ticks <- time.Now()
	runCollectorLoop(ctx, func() bool { return true }, ticks, nil, func(context.Context) {
		t.Error("canceled scheduler started a collection cycle")
	})
}
