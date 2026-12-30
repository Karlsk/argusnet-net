package middleware

import (
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"gitlab.com/pml/network-digital-twin/internal/api/response"
)

// CircuitState 熔断器状态。
type CircuitState int

const (
	StateClosed   CircuitState = iota // 正常状态
	StateOpen                         // 熔断状态
	StateHalfOpen                     // 半开状态
)

// circuitBreaker 三态熔断器实现。
type circuitBreaker struct {
	mu              sync.Mutex
	state           CircuitState
	failures        int
	threshold       int
	timeout         time.Duration
	lastFailureTime time.Time
	halfOpenPending bool
}

// newCircuitBreaker 创建熔断器实例。
func newCircuitBreaker(threshold int, timeout time.Duration) *circuitBreaker {
	return &circuitBreaker{
		state:     StateClosed,
		threshold: threshold,
		timeout:   timeout,
	}
}

// allow 检查请求是否允许通过。
func (cb *circuitBreaker) allow() bool {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	switch cb.state {
	case StateClosed:
		return true
	case StateOpen:
		if time.Since(cb.lastFailureTime) > cb.timeout {
			cb.state = StateHalfOpen
			cb.halfOpenPending = false
			return true
		}
		return false
	case StateHalfOpen:
		if !cb.halfOpenPending {
			cb.halfOpenPending = true
			return true
		}
		return false
	}
	return false
}

// recordSuccess 记录成功请求。
// 在 Closed 态重置连续失败计数，确保仅“连续”达到 threshold 次 5xx 才触发熔断；
// 在 HalfOpen 态探测成功则恢复 Closed。
func (cb *circuitBreaker) recordSuccess() {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	if cb.state == StateHalfOpen {
		cb.state = StateClosed
		cb.failures = 0
		cb.halfOpenPending = false
		return
	}
	if cb.state == StateClosed && cb.failures > 0 {
		cb.failures = 0
	}
}

// recordFailure 记录失败请求。
func (cb *circuitBreaker) recordFailure() {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	cb.failures++
	cb.lastFailureTime = time.Now()

	if cb.state == StateHalfOpen {
		cb.state = StateOpen
		cb.halfOpenPending = false
	} else if cb.failures >= cb.threshold {
		cb.state = StateOpen
	}
}

// stateSnapshot 返回当前熔断器状态。
func (cb *circuitBreaker) stateSnapshot() CircuitState {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	return cb.state
}

// releaseHalfOpen 仅复位 HalfOpen 探测占位标记，不计失败也不切回 Open，
// 防止带 skip_global_cb 标记的外部上游失败在 HalfOpen 探测期造成永久 503 死锁。
func (cb *circuitBreaker) releaseHalfOpen() {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	if cb.state == StateHalfOpen {
		cb.halfOpenPending = false
	}
}

// CBManager 线程安全的动态熔断管理封装
type CBManager struct {
	mu sync.Mutex
	cb *circuitBreaker
}

// SharedCB 全局共享的动态熔断器实例（默认连续 5 次 5xx 错误触发熔断，冷却 30s）
var SharedCB = &CBManager{
	cb: newCircuitBreaker(5, 30*time.Second),
}

// Update 动态更新熔断器的阈值与超时天数
func (m *CBManager) Update(threshold int, timeout time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cb.mu.Lock()
	defer m.cb.mu.Unlock()
	m.cb.threshold = threshold
	m.cb.timeout = timeout
}

// Reset 重置熔断器状态为 Closed
func (m *CBManager) Reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cb.mu.Lock()
	defer m.cb.mu.Unlock()
	m.cb.state = StateClosed
	m.cb.failures = 0
	m.cb.halfOpenPending = false
}

// Allow 校验请求是否被允许通过
func (m *CBManager) Allow() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cb.allow()
}

// RecordFailure 记录请求失败
func (m *CBManager) RecordFailure() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cb.recordFailure()
}

// RecordSuccess 记录请求成功
func (m *CBManager) RecordSuccess() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cb.recordSuccess()
}

// State 返回当前全局熔断器状态。
func (m *CBManager) State() CircuitState {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cb.stateSnapshot()
}

// ReleaseHalfOpen 在外部上游故障跳过全局熔断时释放 HalfOpen 探测槽位，防止永久 503 死锁。
func (m *CBManager) ReleaseHalfOpen() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cb.releaseHalfOpen()
}

// CircuitBreaker 返回三态熔断器中间件。
func CircuitBreaker(args ...any) gin.HandlerFunc {
	var cbInst *circuitBreaker
	if len(args) >= 2 {
		if threshold, ok := args[0].(int); ok {
			if timeout, ok := args[1].(time.Duration); ok {
				cbInst = newCircuitBreaker(threshold, timeout)
			}
		}
	}
	return func(c *gin.Context) {
		allow := func() bool {
			if cbInst != nil {
				return cbInst.allow()
			}
			return SharedCB.Allow()
		}
		recordSuccess := func() {
			if cbInst != nil {
				cbInst.recordSuccess()
			} else {
				SharedCB.RecordSuccess()
			}
		}
		recordFailure := func() {
			if cbInst != nil {
				cbInst.recordFailure()
			} else {
				SharedCB.RecordFailure()
			}
		}
		curState := func() CircuitState {
			if cbInst != nil {
				return cbInst.stateSnapshot()
			}
			return SharedCB.State()
		}
		releaseHalfOpen := func() {
			if cbInst != nil {
				cbInst.releaseHalfOpen()
			} else {
				SharedCB.ReleaseHalfOpen()
			}
		}

		if !allow() {
			response.Fail(c, http.StatusServiceUnavailable, response.CodeCircuitBreakOpen, "service unavailable, circuit breaker open")
			c.Abort()
			return
		}

		c.Next()

		// 外部设备/上游故障标记 skip_global_cb=true 时不计入全局熔断；
		// 若当前处于 HalfOpen 探测期，必须释放 halfOpenPending 槽位防止永久 503 死锁。
		if skip, _ := c.Get("skip_global_cb"); skip == true {
			if curState() == StateHalfOpen {
				releaseHalfOpen()
			}
			return
		}

		status := c.Writer.Status()
		if status >= 500 && status < 600 && status != http.StatusNotImplemented {
			recordFailure()
		} else if status >= 200 && status < 400 {
			recordSuccess()
		}
	}
}
