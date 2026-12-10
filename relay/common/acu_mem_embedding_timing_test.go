package common

import (
	"context"
	"net/http/httptrace"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestACUMemEmbeddingTimingConcurrentSnapshot(t *testing.T) {
	timing := NewACUMemEmbeddingTiming()
	trace := httptrace.ContextClientTrace(timing.Trace(context.Background()))
	var phases sync.WaitGroup
	start := make(chan struct{})
	phases.Add(2)
	go func() {
		defer phases.Done()
		<-start
		trace.GetConn("private.example")
		trace.GotConn(httptrace.GotConnInfo{Reused: true})
		trace.WroteRequest(httptrace.WroteRequestInfo{})
		trace.GotFirstResponseByte()
	}()
	go func() {
		defer phases.Done()
		<-start
		timing.ObserveHTTP(12 * time.Millisecond)
		timing.ObserveBodyRead(3 * time.Millisecond)
		timing.ObserveSettlement(1 * time.Millisecond)
	}()
	close(start)
	timing.LogMessage(18)
	phases.Wait()
	assert.Regexp(t, `^acu_mem_embedding_timing channel_id=18 connection=reused connection_acquire_ms=\d+ request_written=true first_byte_seen=true wait_first_byte_ms=\d+ http_headers_ms=12 read_body_ms=3 settlement_ms=1$`, timing.LogMessage(18))
}
