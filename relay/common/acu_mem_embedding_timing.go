package common

import (
	"context"
	"fmt"
	"net/http/httptrace"
	"sync"
	"time"
)

type ACUMemEmbeddingTiming struct {
	mu           sync.Mutex
	getConn      time.Time
	gotConn      time.Time
	wroteRequest time.Time
	firstByte    time.Time
	reused       bool
	httpHeaders  time.Duration
	bodyRead     time.Duration
	settlement   time.Duration
	traceID      string
	outcome      string
	reason       string
	statusCode   int
}

func NewACUMemEmbeddingTiming() *ACUMemEmbeddingTiming {
	return &ACUMemEmbeddingTiming{httpHeaders: -time.Millisecond, bodyRead: -time.Millisecond, settlement: -time.Millisecond}
}

func (timing *ACUMemEmbeddingTiming) Trace(ctx context.Context) context.Context {
	return httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GetConn: func(string) {
			timing.mu.Lock()
			defer timing.mu.Unlock()
			timing.getConn = time.Now()
			timing.gotConn = time.Time{}
			timing.wroteRequest = time.Time{}
			timing.firstByte = time.Time{}
			timing.reused = false
		},
		GotConn: func(info httptrace.GotConnInfo) {
			timing.mu.Lock()
			defer timing.mu.Unlock()
			timing.gotConn = time.Now()
			timing.reused = info.Reused
		},
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			if info.Err != nil {
				return
			}
			timing.mu.Lock()
			defer timing.mu.Unlock()
			timing.wroteRequest = time.Now()
		},
		GotFirstResponseByte: func() {
			timing.mu.Lock()
			defer timing.mu.Unlock()
			timing.firstByte = time.Now()
		},
	})
}

func (timing *ACUMemEmbeddingTiming) ObserveHTTP(duration time.Duration) {
	timing.mu.Lock()
	defer timing.mu.Unlock()
	timing.httpHeaders = duration
}

func (timing *ACUMemEmbeddingTiming) ObserveBodyRead(duration time.Duration) {
	timing.mu.Lock()
	defer timing.mu.Unlock()
	timing.bodyRead = duration
}

func (timing *ACUMemEmbeddingTiming) ObserveSettlement(duration time.Duration) {
	timing.mu.Lock()
	defer timing.mu.Unlock()
	timing.settlement = duration
}

func (timing *ACUMemEmbeddingTiming) SetTraceID(traceID string) {
	timing.mu.Lock()
	defer timing.mu.Unlock()
	timing.traceID = traceID
}

func (timing *ACUMemEmbeddingTiming) ObserveOutcome(outcome, reason string, statusCode int) {
	timing.mu.Lock()
	defer timing.mu.Unlock()
	timing.outcome = outcome
	timing.reason = reason
	timing.statusCode = statusCode
}

func (timing *ACUMemEmbeddingTiming) LogMessage(channelID int) string {
	timing.mu.Lock()
	defer timing.mu.Unlock()
	connection := "unavailable"
	if !timing.gotConn.IsZero() {
		connection = "new"
		if timing.reused {
			connection = "reused"
		}
	}
	traceID := timing.traceID
	if traceID == "" {
		traceID = "unknown"
	}
	outcome := timing.outcome
	if outcome == "" {
		outcome = "unknown"
	}
	reason := timing.reason
	if reason == "" {
		reason = "unknown"
	}
	return fmt.Sprintf("acu_mem_embedding_timing channel_id=%d connection=%s connection_acquire_ms=%d request_written=%t first_byte_seen=%t wait_first_byte_ms=%d http_headers_ms=%d read_body_ms=%d settlement_ms=%d",
		channelID, connection, embeddingElapsedMS(timing.getConn, timing.gotConn), !timing.wroteRequest.IsZero(), !timing.firstByte.IsZero(),
		embeddingElapsedMS(timing.wroteRequest, timing.firstByte), timing.httpHeaders.Milliseconds(), timing.bodyRead.Milliseconds(), timing.settlement.Milliseconds()) +
		fmt.Sprintf(" trace_id=%s outcome=%s reason=%s status_code=%d", traceID, outcome, reason, timing.statusCode)
}

func embeddingElapsedMS(start time.Time, end time.Time) int64 {
	if start.IsZero() || end.IsZero() || end.Before(start) {
		return -1
	}
	return end.Sub(start).Milliseconds()
}
