package bastion

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
	"sync"
	"time"

	"gitlab.com/pml/network-digital-twin/pkg/auth"
	"gitlab.com/pml/network-digital-twin/pkg/utils"
)

// DefaultTicketTTL 定义 WebSSH 一次性票据默认有效期（30 秒）。
const DefaultTicketTTL = 30 * time.Second

// TicketPayload 保存一次性 WebSSH 票据关联的鉴权主体与目标设备绑定信息。
type TicketPayload struct {
	Claims    *auth.CustomClaims
	DeviceUID string
	TraceID   string
	ExpiresAt time.Time
}

// TicketStore 管理短期一次性 WebSSH 票据，提供并发安全的原子签发、单次核销与过期回收。
type TicketStore struct {
	mu      sync.Mutex
	ttl     time.Duration
	tickets map[string]*TicketPayload
	stopCh  chan struct{}
	stopped sync.Once
	nowFn   func() time.Time
}

// NewTicketStore 创建一次性 WebSSH 票据存储并启动后台过期清扫协程。
func NewTicketStore(ttl time.Duration) *TicketStore {
	if ttl <= 0 {
		ttl = DefaultTicketTTL
	}
	s := &TicketStore{
		ttl:     ttl,
		tickets: make(map[string]*TicketPayload),
		stopCh:  make(chan struct{}),
		nowFn:   time.Now,
	}
	go s.sweepLoop()
	return s
}

// TTL 返回票据有效期配置。
func (s *TicketStore) TTL() time.Duration {
	return s.ttl
}

// Issue 签发绑定目标设备的一次性 32 字节随机 Hex 票据。
func (s *TicketStore) Issue(claims *auth.CustomClaims, deviceUID string) string {
	return s.IssueWithTrace(claims, deviceUID, "")
}

// IssueWithTrace 签发带链路追踪 ID 的一次性 32 字节随机 Hex 票据。
func (s *TicketStore) IssueWithTrace(claims *auth.CustomClaims, deviceUID, traceID string) string {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		// crypto/rand 在现代操作系统上不会失败，兜底 panic 防止生成弱票据
		panic("bastion ticket store: crypto/rand failed: " + err.Error())
	}
	token := hex.EncodeToString(raw[:])

	var clonedClaims *auth.CustomClaims
	if claims != nil {
		cp := *claims
		clonedClaims = &cp
	}

	uid := utils.NormalizeDeviceUID(deviceUID)
	now := s.nowFn()

	s.mu.Lock()
	s.tickets[token] = &TicketPayload{
		Claims:    clonedClaims,
		DeviceUID: uid,
		TraceID:   strings.TrimSpace(traceID),
		ExpiresAt: now.Add(s.ttl),
	}
	s.mu.Unlock()

	return token
}

// Consume 原子核销一次性票据；校验过期时间与目标 deviceUID 绑定，成功后立即删除杜绝重放。
func (s *TicketStore) Consume(ticket, deviceUID string) (*TicketPayload, bool) {
	token := strings.TrimSpace(ticket)
	uid := utils.NormalizeDeviceUID(deviceUID)
	if token == "" || uid == "" {
		return nil, false
	}

	now := s.nowFn()

	s.mu.Lock()
	defer s.mu.Unlock()

	entry, ok := s.tickets[token]
	if !ok {
		return nil, false
	}
	if !now.Before(entry.ExpiresAt) {
		delete(s.tickets, token)
		return nil, false
	}
	if entry.DeviceUID != uid {
		return nil, false
	}

	delete(s.tickets, token)
	cp := *entry
	if entry.Claims != nil {
		claimsCopy := *entry.Claims
		cp.Claims = &claimsCopy
	}
	return &cp, true
}

// Close 停止后台过期票据清扫协程并释放内存中的剩余票据（幂等）。
func (s *TicketStore) Close() {
	s.stopped.Do(func() {
		close(s.stopCh)
	})
	s.mu.Lock()
	clear(s.tickets)
	s.mu.Unlock()
}

func (s *TicketStore) sweepLoop() {
	interval := s.ttl
	if interval > 30*time.Second {
		interval = 30 * time.Second
	}
	if interval < 50*time.Millisecond {
		interval = 50 * time.Millisecond
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			s.sweepExpired()
		case <-s.stopCh:
			return
		}
	}
}

func (s *TicketStore) sweepExpired() {
	now := s.nowFn()
	s.mu.Lock()
	for token, entry := range s.tickets {
		if !now.Before(entry.ExpiresAt) {
			delete(s.tickets, token)
		}
	}
	s.mu.Unlock()
}
