package common

import (
	"sync"
	"time"

	"github.com/bytedance/gopkg/util/gopool"
)

type ConsoleWriterWork struct {
	mu       sync.Mutex
	stopping bool
	fenced   bool
	active   sync.WaitGroup
}

var ConsoleWriters ConsoleWriterWork

func (work *ConsoleWriterWork) Begin() bool {
	work.mu.Lock()
	defer work.mu.Unlock()
	if work.stopping || work.fenced {
		return false
	}
	work.active.Add(1)
	return true
}

func (work *ConsoleWriterWork) SetFenced(fenced bool) {
	work.mu.Lock()
	defer work.mu.Unlock()
	work.fenced = fenced
}

func (work *ConsoleWriterWork) Fenced() bool {
	work.mu.Lock()
	defer work.mu.Unlock()
	return work.fenced
}

func (work *ConsoleWriterWork) Continue(run func()) {
	work.active.Add(1)
	gopool.Go(func() {
		defer work.Done()
		run()
	})
}

func (work *ConsoleWriterWork) Done() {
	work.active.Done()
}

func (work *ConsoleWriterWork) Stop() {
	work.mu.Lock()
	defer work.mu.Unlock()
	work.stopping = true
}

func (work *ConsoleWriterWork) Wait() {
	work.active.Wait()
}

func (work *ConsoleWriterWork) RunPeriodic(interval time.Duration, immediately bool, run func()) {
	for {
		if !immediately {
			time.Sleep(interval)
		}
		if !work.Begin() {
			work.mu.Lock()
			stopping := work.stopping
			work.mu.Unlock()
			if stopping {
				return
			}
			immediately = false
			continue
		}
		func() {
			defer work.Done()
			run()
		}()
		immediately = false
	}
}
