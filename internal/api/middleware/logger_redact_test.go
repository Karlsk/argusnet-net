package middleware

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestLoggerRedactsQuery(t *testing.T) {
	var buf bytes.Buffer
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	for _, tt := range []struct{ name, raw, want string }{
		{"empty", "", ""},
		{"unchanged", "q=a%20b&cols=120&x=a+b&flag&&q=c%3Bd", "q=a%20b&cols=120&x=a+b&flag&&q=c%3Bd"},
		{"repeated", "ticket=private&cols=120&ticket=private2=", "ticket=***&cols=120&ticket=***"},
		{"escaped", "ti%63ket=private", "ti%63ket=***"},
		{"mixed-case", "TiCkEt=private", "TiCkEt=***"},
		{"tokens", "token=private&access_token=private&refresh_token=private", "token=***&access_token=***&refresh_token=***"},
		{"keys", "api_key=private&apikey=private&password=private&secret=private", "api_key=***&apikey=***&password=***&secret=***"},
		{"bad-key", "cols=1&%zz=private", ""},
		{"bad-value", "ticket=private&q=%zz", ""},
		{"semicolon", "cols=1;ticket=private", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			buf.Reset()
			engine := gin.New()
			engine.Use(Logger())
			engine.GET("/test", func(c *gin.Context) {
				require.Equal(t, tt.raw, c.Request.URL.RawQuery)
				c.Status(http.StatusBadRequest)
			})
			engine.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/test?"+tt.raw, nil))
			require.NotContains(t, buf.String(), "private")
			var entry map[string]any
			require.NoError(t, json.Unmarshal(buf.Bytes(), &entry))
			require.Equal(t, tt.want, entry["query"])
		})
	}
}
