package bastion

import (
	"encoding/hex"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/pkg/auth"
)

func TestTicketStore_IssueAndConsumeOnce(t *testing.T) {
	store := NewTicketStore(30 * time.Second)
	defer store.Close()

	claims := &auth.CustomClaims{
		Username: "netops-alice",
		Name:     "Alice",
	}

	ticket1 := store.Issue(claims, "device:NJ-PE-01")
	ticket2 := store.IssueWithTrace(claims, "NJ-PE-01", "trace-xyz")

	// 32 字节随机 Hex = 64 字符且每次唯一
	require.Len(t, ticket1, 64)
	require.Len(t, ticket2, 64)
	assert.NotEqual(t, ticket1, ticket2)
	_, err := hex.DecodeString(ticket1)
	require.NoError(t, err)

	// 跨设备使用应拒绝且不泄漏票据内容
	payload, ok := store.Consume(ticket1, "SH-PE-02")
	assert.False(t, ok)
	assert.Nil(t, payload)

	// 正确设备（带/不带 device: 前缀均可匹配）首次消费成功
	payload, ok = store.Consume(ticket1, "NJ-PE-01")
	require.True(t, ok)
	require.NotNil(t, payload)
	assert.Equal(t, "NJ-PE-01", payload.DeviceUID)
	require.NotNil(t, payload.Claims)
	assert.Equal(t, "netops-alice", payload.Claims.Username)

	// 二次重放必须失败
	payload, ok = store.Consume(ticket1, "NJ-PE-01")
	assert.False(t, ok)
	assert.Nil(t, payload)

	// TraceID 透传校验
	payload2, ok := store.Consume(ticket2, "device:NJ-PE-01")
	require.True(t, ok)
	require.NotNil(t, payload2)
	assert.Equal(t, "trace-xyz", payload2.TraceID)
}

func TestTicketStore_Expiration(t *testing.T) {
	now := time.Date(2026, 12, 15, 16, 0, 0, 0, time.UTC)
	store := NewTicketStore(30 * time.Second)
	defer store.Close()
	store.nowFn = func() time.Time { return now }

	ticket := store.Issue(&auth.CustomClaims{Username: "bob"}, "BJ-CR-01")

	// 30s 内有效边界前（推进 31s）应过期
	now = now.Add(31 * time.Second)
	payload, ok := store.Consume(ticket, "BJ-CR-01")
	assert.False(t, ok)
	assert.Nil(t, payload)
}

func TestTicketStore_ConcurrentConsumeOnlyOneSucceeds(t *testing.T) {
	store := NewTicketStore(30 * time.Second)
	defer store.Close()

	ticket := store.Issue(&auth.CustomClaims{Username: "charlie"}, "GZ-PE-01")

	const workers = 32
	var wins atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})

	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if payload, ok := store.Consume(ticket, "GZ-PE-01"); ok && payload != nil {
				wins.Add(1)
			}
		}()
	}

	close(start)
	wg.Wait()
	assert.Equal(t, int32(1), wins.Load(), "atomic one-time ticket must succeed exactly once")
}
