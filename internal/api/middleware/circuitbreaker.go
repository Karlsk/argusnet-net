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
func (cb *circuitBreaker) recordSuccess() {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	if cb.state == StateHalfOpen {
		cb.state = StateClosed
		cb.failures = 0
		cb.halfOpenPending = false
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

// CircuitBreaker 返回三态熔断器中间件。
func CircuitBreaker() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !SharedCB.Allow() {
			response.Fail(c, http.StatusServiceUnavailable, response.CodeCircuitBreakOpen, "service unavailable, circuit breaker open")
			c.Abort()
			return
		}

		c.Next()

		status := c.Writer.Status()
		if status >= 500 && status < 600 {
			SharedCB.RecordFailure()
		} else {
			SharedCB.RecordSuccess()
		}
	}
}
