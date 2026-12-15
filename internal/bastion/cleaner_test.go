package bastion

import (
	"fmt"
	"strings"
	"testing"
)

func TestCleanAndTruncateOutput_BasicCleaning(t *testing.T) {
	raw := "\x1b[32m<NJ-SCT-R01>display interface brief\r\n" +
		"Interface                   PHY   Protocol  InUti OutUti\r\n" +
		"GE1/0/1                     up    up        12%   15%\r\n" +
		"  ---- More ----\r\n" +
		"GE1/0/2                     down  down      0%    0%\r\n" +
		"<NJ-SCT-R01>\x1b[0m\r\n"

	cleaned, totalLines, truncated := CleanAndTruncateOutput(raw, "display interface brief", 0)
	if truncated {
		t.Fatalf("short output should not be truncated")
	}
	if totalLines != 4 {
		t.Errorf("totalLines = %d, want 4; cleaned=%q", totalLines, cleaned)
	}
	if strings.Contains(cleaned, "\x1b") || strings.Contains(cleaned, "<NJ-SCT-R01>") || strings.Contains(cleaned, "More") {
		t.Errorf("ANSI / prompt / More not stripped: %q", cleaned)
	}
	if !strings.Contains(cleaned, "GE1/0/1") || !strings.Contains(cleaned, "GE1/0/2") {
		t.Errorf("missing interface content: %q", cleaned)
	}
}

func TestCleanAndTruncateOutput_HeadTail200Lines(t *testing.T) {
	var b strings.Builder
	b.WriteString("display bgp peer\r\n")
	for i := 1; i <= 200; i++ {
		// 每行约 55 字节，200 行约 11KB > 8KB，且保留前 80 + 后 40 = 120 行约 6.6KB < 8KB
		b.WriteString(fmt.Sprintf("LINE-%03d peer 10.0.%d.%d Established rx=1000 tx=1000\r\n", i, i/256, i%256))
	}
	b.WriteString("<Core-R01>\r\n")

	cleaned, totalLines, truncated := CleanAndTruncateOutput(b.String(), "display bgp peer", DefaultMaxCleanOutputBytes)
	if !truncated {
		t.Fatal("expected 200-line (>8KB) output to be truncated")
	}
	if totalLines != 200 {
		t.Errorf("totalLines = %d, want 200", totalLines)
	}
	if len(cleaned) > DefaultMaxCleanOutputBytes {
		t.Errorf("len(cleaned) = %d, exceeds %d", len(cleaned), DefaultMaxCleanOutputBytes)
	}
	if !strings.Contains(cleaned, "LINE-001") || !strings.Contains(cleaned, "LINE-080") {
		t.Errorf("expected head lines 1..80 preserved")
	}
	if strings.Contains(cleaned, "LINE-100") {
		t.Errorf("expected middle line 100 omitted")
	}
	if !strings.Contains(cleaned, "LINE-161") || !strings.Contains(cleaned, "LINE-200") {
		t.Errorf("expected tail lines 161..200 preserved")
	}
	if !strings.Contains(cleaned, "omitted 80 lines, total 200 lines") {
		t.Errorf("expected omitted summary notice, got: %s", cleaned)
	}
}

func TestCleanAndTruncateOutput_SingleHugeLineByteFallback(t *testing.T) {
	huge := "HEADER-" + strings.Repeat("X", 12000) + "-FOOTER"
	cleaned, totalLines, truncated := CleanAndTruncateOutput(huge, "", 512)
	if !truncated {
		t.Fatal("expected huge single line to be truncated")
	}
	if totalLines != 1 {
		t.Errorf("totalLines = %d, want 1", totalLines)
	}
	if len(cleaned) > 512 {
		t.Errorf("len(cleaned) = %d, want <= 512", len(cleaned))
	}
	if !strings.HasPrefix(cleaned, "HEADER-") || !strings.HasSuffix(cleaned, "-FOOTER") {
		t.Errorf("byte fallback should preserve head and tail markers")
	}
}
