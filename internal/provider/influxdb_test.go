package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInfluxClient_PingV1(t *testing.T) {
	t.Run("v1 success with ping and query", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/ping":
				w.Header().Set("X-Influxdb-Version", "1.8.10")
				w.WriteHeader(http.StatusNoContent)
			case "/query":
				user, pass, ok := r.BasicAuth()
				assert.True(t, ok)
				assert.Equal(t, "admin", user)
				assert.Equal(t, "secret", pass)
				assert.Equal(t, "telegraf", r.URL.Query().Get("db"))
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"results":[]}`))
			default:
				http.NotFound(w, r)
			}
		}))
		defer ts.Close()

		client, err := NewInfluxClient(InfluxDBConfig{
			Version:  "v1",
			URL:      ts.URL,
			Database: "telegraf",
			Username: "admin",
			Password: "secret",
		})
		require.NoError(t, err)

		res, err := client.Ping(context.Background())
		require.NoError(t, err)
		assert.True(t, res.Connected)
		assert.Equal(t, "v1", res.MajorVersion)
		assert.Equal(t, "1.8.10", res.ServerVersion)
		assert.Contains(t, res.Message, "telegraf")
	})

	t.Run("v1 auth failed", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/ping" {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			if r.URL.Path == "/query" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			http.NotFound(w, r)
		}))
		defer ts.Close()

		client, err := NewInfluxClient(InfluxDBConfig{
			Version:  "v1",
			URL:      ts.URL,
			Database: "metrics",
			Username: "bad_user",
			Password: "bad_password",
		})
		require.NoError(t, err)

		_, err = client.Ping(context.Background())
		assert.ErrorIs(t, err, ErrInfluxAuthFailed)
	})
}

func TestInfluxClient_PingV2(t *testing.T) {
	t.Run("v2 success with health and token bucket check", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/health":
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"status":"pass","version":"2.7.5"}`))
			case "/api/v2/buckets":
				auth := r.Header.Get("Authorization")
				assert.Equal(t, "Token my-secret-token", auth)
				assert.Equal(t, "network-telemetry", r.URL.Query().Get("name"))
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"buckets":[{"name":"network-telemetry"}]}`))
			default:
				http.NotFound(w, r)
			}
		}))
		defer ts.Close()

		client, err := NewInfluxClient(InfluxDBConfig{
			Version: "v2",
			URL:     ts.URL,
			Token:   "my-secret-token",
			Org:     "network-ops",
			Bucket:  "network-telemetry",
		})
		require.NoError(t, err)

		res, err := client.Ping(context.Background())
		require.NoError(t, err)
		assert.True(t, res.Connected)
		assert.Equal(t, "v2", res.MajorVersion)
		assert.Contains(t, res.Message, "network-telemetry")
	})

	t.Run("v2 token invalid", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/health" {
				w.WriteHeader(http.StatusOK)
				return
			}
			if r.URL.Path == "/api/v2/buckets" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			http.NotFound(w, r)
		}))
		defer ts.Close()

		client, err := NewInfluxClient(InfluxDBConfig{
			Version: "v2",
			URL:     ts.URL,
			Token:   "invalid-token",
			Bucket:  "my-bucket",
		})
		require.NoError(t, err)

		_, err = client.Ping(context.Background())
		assert.ErrorIs(t, err, ErrInfluxAuthFailed)
	})
}

func TestInfluxClient_AutoDetect(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ping":
			w.Header().Set("X-Influxdb-Version", "1.7.9")
			w.WriteHeader(http.StatusNoContent)
		case "/query":
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	client, err := NewInfluxClient(InfluxDBConfig{
		Version:  "auto",
		URL:      ts.URL,
		Database: "default_db",
	})
	require.NoError(t, err)

	res, err := client.Ping(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "v1", res.MajorVersion)
}

func TestInfluxClient_QueryMetricSeries(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/query", r.URL.Path)
		assert.Equal(t, "monitor", r.URL.Query().Get("db"))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{
			"results": [
				{
					"statement_id": 0,
					"series": [
						{
							"name": "dev_cpu_monitor",
							"columns": ["time", "val"],
							"values": [
								["2026-10-20T10:00:00Z", 45.5],
								["2026-10-20T10:01:00Z", 52.3]
							]
						}
					]
				}
			]
		}`))
	}))
	defer ts.Close()

	client, err := NewInfluxClient(InfluxDBConfig{
		Version:  "v1",
		URL:      ts.URL,
		Database: "monitor",
	})
	require.NoError(t, err)

	points, err := client.QueryMetricSeries(context.Background(), "dev_cpu_monitor", "usage", "device", "CORE-01", "1h")
	require.NoError(t, err)
	require.Len(t, points, 2)
	assert.Equal(t, 45.5, points[0].Value)
	assert.Equal(t, 52.3, points[1].Value)
}
