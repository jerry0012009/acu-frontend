package common

import (
	"sync"
	"time"
)

type ConsoleWriterWork struct {
	mu       sync.Mutex
	stopping bool
	active   sync.WaitGroup
}

var ConsoleWriters ConsoleWriterWork

func (work *ConsoleWriterWork) Begin() bool {
	work.mu.Lock()
	defer work.mu.Unlock()
	if work.stopping {
		return false
	}
	work.active.Add(1)
	return true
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
			return
		}
		func() {
			defer work.Done()
			run()
		}()
		immediately = false
	}
}
