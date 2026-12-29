package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gitlab.com/pml/network-digital-twin/internal/connector"
)

// TestCollectVPN_MultiPage: VPN 分页多页遍历。
func TestCollectVPN_MultiPage(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/oauth/token", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"access_token": "tok", "expires_in": 3600})
	})
	var reqCount int
	mux.HandleFunc("/api/no/config/ietf-l3vpn-ntw:l3vpn-ntw/page", func(w http.ResponseWriter, r *http.Request) {
		reqCount++
		json.NewEncoder(w).Encode(map[string]any{
			"page_num": reqCount, "page_size": 1, "total_elements": 2, "total_pages": 2,
			"content": []map[string]any{
				{
					"vpn-services": map[string]any{
						"vpn-service": []any{
							map[string]any{"vpn-id": fmt.Sprintf("vpn-%d", reqCount), "svc-name": fmt.Sprintf("VPN-%d", reqCount)},
						},
					},
				},
			},
		})
	})
	mux.HandleFunc("/api/no/config/ietf-l2vpn-svc:l2vpn-svc/page", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"page_num": 1, "page_size": 100, "total_elements": 0, "total_pages": 1,
			"content": []map[string]any{},
		})
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	c := newTestConnector(t, server.URL)
	resources, err := c.Collect(context.Background(), "VPN")
	require.NoError(t, err)
	assert.Len(t, resources, 2) // 2 页 * 1 条 = 2 条 L3VPN
	assert.Equal(t, "vpn-1", resources[0].Properties["vpn_id"])
	assert.Equal(t, "vpn-2", resources[1].Properties["vpn_id"])
}

// TestCollectISIS_DeviceFailure: 部分设备 ISIS 失败，其他设备继续采集。
func TestCollectISIS_DeviceFailure(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/oauth/token", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"access_token": "tok", "expires_in": 3600})
	})
	mux.HandleFunc("/api/no/config/terra-pe:peInfos/peInfos", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"peInfo": []map[string]any{
				{"id": "d1", "name": "DEV-OK", "vendor-id": "H3C"},
				{"id": "d2", "name": "DEV-FAIL", "vendor-id": "H3C"},
			},
		})
	})
	// ISIS 接口：DEV-OK 返回正常，DEV-FAIL 返回 500
	mux.HandleFunc("/restconf/operations/oper-rpc:isis-neighbor", func(w http.ResponseWriter, r *http.Request) {
		var reqBody map[string]any
		json.NewDecoder(r.Body).Decode(&reqBody)
		input, _ := reqBody["input"].(map[string]any)
		peName, _ := input["pe-name"].(string)

		if peName == "DEV-FAIL" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"output": map[string]any{
				"isis-neighbor-result": "System ID: PEER1\nInterface: eth0     Circuit Id:  001\nState: Up     HoldTime: 25s        Type: L2           PRI: --\nArea address(es): 49.0001\n",
			},
		})
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	c := newTestConnector(t, server.URL)
	resources, err := c.Collect(context.Background(), "ISIS")
	require.Error(t, err)
	assert.Len(t, resources, 1) // 只有 DEV-OK 的 1 个邻居
}

// TestCollectBGP_DeviceFailure: 部分设备 BGP 失败，其他设备继续采集。
func TestCollectBGP_DeviceFailure(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/oauth/token", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"access_token": "tok", "expires_in": 3600})
	})
	mux.HandleFunc("/api/no/config/terra-pe:peInfos/peInfos", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"peInfo": []map[string]any{
				{"id": "d1", "name": "DEV-OK", "vendor-id": "H3C"},
				{"id": "d2", "name": "DEV-FAIL", "vendor-id": "H3C"},
			},
		})
	})
	mux.HandleFunc("/restconf/operations/oper-rpc:bgp-peer-config", func(w http.ResponseWriter, r *http.Request) {
		var reqBody map[string]any
		json.NewDecoder(r.Body).Decode(&reqBody)
		input, _ := reqBody["input"].(map[string]any)
		peName, _ := input["pe-name"].(string)

		if peName == "DEV-FAIL" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"output": map[string]any{
				"current-config-result": " BGP local router ID: 10.0.0.1\n Local AS number: 65000\n Peer                    AS  MsgRcvd  MsgSent OutQ  PrefRcv Up/Down  State\n 10.0.0.2              65000      100       90    0       10 100h20m Established\n",
			},
		})
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	c := newTestConnector(t, server.URL)
	resources, err := c.Collect(context.Background(), "BGP")
	require.Error(t, err)
	assert.Len(t, resources, 1) // 只有 DEV-OK 的 1 个 peer
}

// TestTokenAutoRefresh: Token 过期后自动刷新。
func TestTokenAutoRefresh(t *testing.T) {
	var tokenCount int
	mux := http.NewServeMux()
	mux.HandleFunc("/oauth/token", func(w http.ResponseWriter, r *http.Request) {
		tokenCount++
		json.NewEncoder(w).Encode(map[string]any{
			"access_token": fmt.Sprintf("token-%d", tokenCount),
			"expires_in":   1, // 1 秒后过期，触发自动刷新
		})
	})
	mux.HandleFunc("/api/no/config/terra-pe:peInfos/peInfos", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"peInfo": []map[string]any{}})
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	c := newTestConnector(t, server.URL)

	// 第一次调用触发 Token 获取
	_, err := c.Collect(context.Background(), "Device")
	require.NoError(t, err)
	assert.Equal(t, 1, tokenCount)

	// 等待 Token 过期（1s + 60s 缓冲内，但 ensureToken 检查 tokenExp.Add(-60s)，1s 的 token 立刻被认为过期）
	time.Sleep(100 * time.Millisecond)

	// 第二次调用应触发刷新
	_, err = c.Collect(context.Background(), "Device")
	require.NoError(t, err)
	assert.Equal(t, 2, tokenCount) // Token 被刷新了
}

// TestExtractSegmentLists_MultiPathUnique: 验证同一 Tunnel 下多条路径具有不同的 segment_list_id，避免 URI 冲突。
func TestExtractSegmentLists_MultiPathUnique(t *testing.T) {
	rawList := []map[string]any{
		{
			"instance-id": "tunnel-100",
			"te-tuples": []any{
				map[string]any{
					"explicit-tunnel": []any{
						map[string]any{
							"tunnel-name": "Tunnel5002",
							"te-path": []any{
								map[string]any{
									"explicit-path": []any{
										map[string]any{"hop-type": "NODE_SID", "node-id": "R1"},
										map[string]any{"hop-type": "NODE_SID", "node-id": "R2"},
									},
								},
							},
						},
						map[string]any{
							"tunnel-name": "Tunnel5002",
							"te-path": []any{
								map[string]any{
									"explicit-path": []any{
										map[string]any{"hop-type": "NODE_SID", "node-id": "R3"},
									},
								},
							},
						},
					},
				},
			},
		},
	}

	resources := extractSegmentLists(rawList)
	require.Len(t, resources, 2)

	assert.Equal(t, "tunnel-100_Tunnel5002", resources[0].ID)
	assert.Equal(t, 2, resources[0].Properties["hop_count"])

	assert.Equal(t, "tunnel-100_Tunnel5002_path1", resources[1].ID)
	assert.Equal(t, 1, resources[1].Properties["hop_count"])
	assert.NotEqual(t, resources[0].ID, resources[1].ID, "主备路径必须具有不同 ID 以免 URI 冲突")
}

func TestControllerConnector_FetchDeviceCredentials_InlineAndZeroLeakToGraph(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth/token":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"tok","expires_in":3600}`))
		case "/api/no/config/terra-pe:peInfos/peInfos":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"peInfo": [
					{
						"id": "dev-1",
						"name": "NJ-PE-01",
						"vendor-id": "Huawei",
						"management-ip": "10.0.0.1",
						"ssh-username": "netops",
						"ssh-password": "SuperSecretPassword!",
						"ssh-port": 2222
					},
					{
						"id": "dev-2",
						"name": "NJ-PE-02",
						"vendor-id": "Huawei",
						"management-ip": "10.0.0.2",
						"ssh_username": "keyops",
						"private_key": "-----BEGIN RSA PRIVATE KEY-----\nMOCK\n-----END RSA PRIVATE KEY-----",
						"privilege_level": "READ_WRITE"
					},
					{
						"id": "dev-3",
						"name": "NJ-PE-03",
						"vendor-id": "Huawei",
						"management-ip": "10.0.0.3"
					}
				]
			}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	httpClient := connector.NewHTTPClient(connector.WithBaseURL(srv.URL))
	client := NewControllerClient("ctrl-prod", httpClient, map[string]any{
		"base_url": srv.URL,
		"username": "u",
		"password": "p",
	})
	conn := NewControllerConnector("ctrl-prod", client, []string{"Device"}, srv.URL)

	// 1. Collect("Device") 严禁向 Resource.Properties 泄漏任何明文密码或私钥
	resources, err := conn.Collect(context.Background(), "Device")
	require.NoError(t, err)
	require.Len(t, resources, 3)
	for _, res := range resources {
		rawJSON, mErr := json.Marshal(res.Properties)
		require.NoError(t, mErr)
		assert.NotContains(t, string(rawJSON), "SuperSecretPassword!")
		assert.NotContains(t, string(rawJSON), "BEGIN RSA PRIVATE KEY")
		assert.NotContains(t, string(rawJSON), "ssh_password")
		assert.NotContains(t, string(rawJSON), "ssh-password")
	}

	// 2. FetchDeviceCredentials 准确提取 2 条有效凭据，跳过无凭据设备 dev-3
	var fetcher connector.DeviceCredentialFetcher = conn
	creds, err := fetcher.FetchDeviceCredentials(context.Background())
	require.NoError(t, err)
	require.Len(t, creds, 2)

	assert.Equal(t, connector.DeviceCredentialRecord{
		DeviceUID:      "NJ-PE-01",
		ConnectorName:  "ctrl-prod",
		SSHPort:        2222,
		Username:       "netops",
		AuthType:       "PASSWORD",
		PlainSecret:    "SuperSecretPassword!",
		PrivilegeLevel: "READ_ONLY",
	}, creds[0])

	assert.Equal(t, "NJ-PE-02", creds[1].DeviceUID)
	assert.Equal(t, 22, creds[1].SSHPort)
	assert.Equal(t, "keyops", creds[1].Username)
	assert.Equal(t, "PRIVATE_KEY", creds[1].AuthType)
	assert.Contains(t, creds[1].PlainSecret, "BEGIN RSA PRIVATE KEY")
	assert.Equal(t, "READ_WRITE", creds[1].PrivilegeLevel)
}

func TestControllerConnector_FetchDeviceCredentials_DedicatedEndpointAndFieldMap(t *testing.T) {
	dedicatedCalled := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth/token":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"tok","expires_in":3600}`))
		case "/api/custom/device-creds":
			dedicatedCalled = true
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"data": [
					{"dev_code": "SH-CR-01", "acct": "ro_user", "pwd": "Pwd#2026", "tcp_port": "2200"}
				]
			}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	httpClient := connector.NewHTTPClient(connector.WithBaseURL(srv.URL))
	client := NewControllerClient("ctrl-custom", httpClient, map[string]any{
		"base_url": srv.URL,
		"username": "u",
		"password": "p",
		"api_paths": map[string]any{
			"device_credentials": "/api/custom/device-creds",
		},
		"credential_field_map": map[string]any{
			"device_uid": "dev_code",
			"username":   "acct",
			"password":   "pwd",
			"ssh_port":   "tcp_port",
		},
	})
	conn := NewControllerConnector("ctrl-custom", client, []string{"Device"}, srv.URL)

	creds, err := conn.FetchDeviceCredentials(context.Background())
	require.NoError(t, err)
	assert.True(t, dedicatedCalled, "should call dedicated device_credentials endpoint")
	require.Len(t, creds, 1)
	assert.Equal(t, "SH-CR-01", creds[0].DeviceUID)
	assert.Equal(t, "ro_user", creds[0].Username)
	assert.Equal(t, "Pwd#2026", creds[0].PlainSecret)
	assert.Equal(t, 2200, creds[0].SSHPort)
}

func TestControllerConnector_FetchDeviceCredentials_EmptyWhenNoCredFields(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth/token":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"tok","expires_in":3600}`))
		case "/api/no/config/terra-pe:peInfos/peInfos":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"peInfo":[{"id":"1","name":"R1","management-ip":"10.0.0.1"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	httpClient := connector.NewHTTPClient(connector.WithBaseURL(srv.URL))
	client := NewControllerClient("ctrl-empty", httpClient, map[string]any{
		"base_url": srv.URL,
		"username": "u",
		"password": "p",
	})
	conn := NewControllerConnector("ctrl-empty", client, []string{"Device"}, srv.URL)

	creds, err := conn.FetchDeviceCredentials(context.Background())
	require.NoError(t, err)
	assert.Empty(t, creds)
}

func TestVPNPartialFailure(t *testing.T) {
	server := setupMockServer(t)
	defer server.Close()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "l2vpn") {
			http.Error(w, "unavailable", http.StatusBadRequest)
			return
		}
		server.Config.Handler.ServeHTTP(w, r)
	}))
	defer proxy.Close()
	_, err := newTestConnector(t, proxy.URL).Collect(t.Context(), "VPN")
	require.Error(t, err)
}

func TestControllerConnector_FetchDeviceCredentials_WhitespacePasswordKeptVerbatim(t *testing.T) {
	// 密码是原值字段：纯空白密码是合法密码，必须原样进入凭据记录，不能被当成“空”丢弃；
	// 标识类字段（用户名）仍去空白。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth/token":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"tok","expires_in":3600}`))
		case "/api/custom/device-creds":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"data": [
					{"dev_code": "SH-CR-01", "acct": "  ro_user  ", "pwd": "   "},
					{"dev_code": "SH-CR-02", "acct": "ops", "pwd": " Pwd#2026 "}
				]
			}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	httpClient := connector.NewHTTPClient(connector.WithBaseURL(srv.URL))
	client := NewControllerClient("ctrl-custom", httpClient, map[string]any{
		"base_url": srv.URL,
		"username": "u",
		"password": "p",
		"api_paths": map[string]any{
			"device_credentials": "/api/custom/device-creds",
		},
		"credential_field_map": map[string]any{
			"device_uid": "dev_code",
			"username":   "acct",
			"password":   "pwd",
		},
	})
	conn := NewControllerConnector("ctrl-custom", client, []string{"Device"}, srv.URL)

	creds, err := conn.FetchDeviceCredentials(context.Background())
	require.NoError(t, err)
	require.Len(t, creds, 2)
	assert.Equal(t, "ro_user", creds[0].Username, "identifier fields keep trimming")
	assert.Equal(t, "   ", creds[0].PlainSecret, "whitespace-only password must be kept verbatim")
	assert.Equal(t, "ops", creds[1].Username)
	assert.Equal(t, " Pwd#2026 ", creds[1].PlainSecret, "password with surrounding spaces must be kept verbatim")
}
