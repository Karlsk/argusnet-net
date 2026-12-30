package controller

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/connector"
)

func TestControllerClient_DefaultRandomDeviceID(t *testing.T) {
	httpClient := connector.NewHTTPClient(connector.WithBaseURL("http://127.0.0.1"))
	c1 := NewControllerClient("ctrl-1", httpClient, map[string]any{"username": "u", "password": "p"})
	c2 := NewControllerClient("ctrl-2", httpClient, map[string]any{"username": "u", "password": "p"})

	require.NotEmpty(t, c1.deviceID)
	require.NotEmpty(t, c2.deviceID)
	require.NotEqual(t, c1.deviceID, c2.deviceID, "each instance without configured device_id should get a unique UUID")
}

func TestControllerClient_401ForcesTokenRefreshAndRetryOnce(t *testing.T) {
	var tokenCalls atomic.Int32
	var deviceCalls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth/token":
			n := tokenCalls.Add(1)
			tok := "token-1"
			if n >= 2 {
				tok = "token-2"
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": tok,
				"expires_in":   3600,
			})
		case "/api/devices":
			deviceCalls.Add(1)
			if r.Header.Get("Authorization") != "Bearer token-2" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"peInfo": []map[string]any{{"name": "PE-01"}},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	httpClient := connector.NewHTTPClient(
		connector.WithBaseURL(srv.URL),
		connector.WithAuth(connector.AuthConfig{Type: "bearer"}),
	)
	client := NewControllerClient("ctrl-1", httpClient, map[string]any{
		"base_url":  srv.URL,
		"token_url": "/oauth/token",
		"username":  "u",
		"password":  "p",
		"api_paths": map[string]any{
			"devices": "/api/devices",
		},
	})

	devices, err := client.FetchDevices(context.Background())
	require.NoError(t, err)
	require.Len(t, devices, 1)
	require.Equal(t, int32(2), tokenCalls.Load(), "should refresh token once on 401")
	require.Equal(t, int32(2), deviceCalls.Load(), "should retry device fetch once after token refresh")
}

func TestControllerClient_401RetryBoundedToOnce(t *testing.T) {
	var tokenCalls atomic.Int32
	var deviceCalls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth/token":
			tokenCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "always-rejected",
				"expires_in":   3600,
			})
		case "/api/devices":
			deviceCalls.Add(1)
			w.WriteHeader(http.StatusUnauthorized)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	httpClient := connector.NewHTTPClient(
		connector.WithBaseURL(srv.URL),
		connector.WithAuth(connector.AuthConfig{Type: "bearer"}),
	)
	client := NewControllerClient("ctrl-1", httpClient, map[string]any{
		"base_url":  srv.URL,
		"token_url": "/oauth/token",
		"username":  "u",
		"password":  "p",
		"api_paths": map[string]any{
			"devices": "/api/devices",
		},
	})

	_, err := client.FetchDevices(context.Background())
	require.Error(t, err)
	require.Contains(t, err.Error(), "401")
	require.Equal(t, int32(2), tokenCalls.Load())
	require.Equal(t, int32(2), deviceCalls.Load())
}

func TestControllerClient_FetchTopology_EmptySlicesNotNull(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/oauth/token":
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "tok", "expires_in": 3600})
		case "/api/topology":
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	httpClient := connector.NewHTTPClient(
		connector.WithBaseURL(srv.URL),
		connector.WithAuth(connector.AuthConfig{Type: "bearer"}),
	)
	client := NewControllerClient("ctrl-1", httpClient, map[string]any{
		"base_url":  srv.URL,
		"token_url": "/oauth/token",
		"username":  "u",
		"password":  "p",
		"api_paths": map[string]any{"topology": "/api/topology"},
	})

	res, err := client.FetchTopology(context.Background())
	require.NoError(t, err)
	require.NotNil(t, res.Nodes)
	require.NotNil(t, res.Links)
	raw, err := json.Marshal(res)
	require.NoError(t, err)
	require.Contains(t, string(raw), `"nodes":[]`)
	require.Contains(t, string(raw), `"links":[]`)
}
