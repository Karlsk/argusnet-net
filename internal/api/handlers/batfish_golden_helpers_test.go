package handlers

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// 本文件提供 Batfish 导出样本的读写与比较。样本是 testdata/batfish/<用例>.yaml，
// 内容是用例名，加上按归档顺序列出的条目名与未压缩内容。

// goldenDir 存放 Batfish 导出的稳定样本，每个用例一个 YAML 清单。
const goldenDir = "testdata/batfish"

// goldenHeader 是样本文件的首两行，说明怎样重新生成。
const goldenHeader = "# Batfish export golden sample. After an intended export change, regenerate with\n" +
	"# \"go test ./internal/api/handlers -run TestBatfishExportHandler_Golden -update-golden\" and review the diff."

// updateBatfishGolden 为真时 TestBatfishExportHandler_Golden 用当前导出覆盖样本文件。
var updateBatfishGolden = flag.Bool("update-golden", false, "rewrite Batfish export golden samples with the current output")

// goldenEntry 是 ZIP 里的一个条目：条目名和未压缩内容的原始字节。
type goldenEntry struct {
	Name    goldenContent `yaml:"name"`
	Content goldenContent `yaml:"content"`
}

// goldenManifest 是一个用例的样本：条目按归档顺序列出，同名条目不合并。
type goldenManifest struct {
	Name    goldenContent `yaml:"name"`
	Entries []goldenEntry `yaml:"entries"`
}

// goldenContent 是必须逐字节保存的文本。能原样读回的交给默认样式（多行文本保存成字面块，
// 便于在 diff 里审阅），其余用双引号转义，非 UTF-8 的内容用 !!binary。
// yaml.v3 的默认样式会丢掉开头的换行、把只含换行的文本折叠，所以不能全部交给它。
type goldenContent string

// MarshalYAML 实现 yaml.Marshaler。
func (c goldenContent) MarshalYAML() (any, error) {
	s := string(c)
	switch {
	case literalGoldenContent(s):
		return s, nil
	case utf8.ValidString(s):
		return &yaml.Node{Kind: yaml.ScalarNode, Style: yaml.DoubleQuotedStyle, Value: s}, nil
	default:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!binary", Value: base64.StdEncoding.EncodeToString([]byte(s))}, nil
	}
}

// literalGoldenContent 判断默认样式能否原样读回：不含换行，或者不以换行开头、以单个换行结尾，
// 且不含 CR 和制表符。
func literalGoldenContent(s string) bool {
	first := strings.IndexByte(s, '\n')
	if first < 0 {
		return true
	}
	return first > 0 && strings.HasSuffix(s, "\n") && !strings.HasSuffix(s, "\n\n") && !strings.ContainsAny(s, "\r\t")
}

// encodeGoldenManifest 编码样本清单，并确认读回的结果与输入一致。
func encodeGoldenManifest(m goldenManifest) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString(goldenHeader + "\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(m); err != nil {
		return nil, fmt.Errorf("encode golden manifest %q: %w", m.Name, err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("close golden manifest %q: %w", m.Name, err)
	}

	back, err := parseGoldenManifest(buf.Bytes())
	if err != nil {
		return nil, fmt.Errorf("golden manifest %q does not read back: %w", m.Name, err)
	}
	if back.Name != m.Name || len(diffGoldenEntries(back.Entries, m.Entries)) > 0 {
		return nil, fmt.Errorf("golden manifest %q does not read back unchanged: %s",
			m.Name, strings.Join(diffGoldenEntries(back.Entries, m.Entries), "; "))
	}
	return buf.Bytes(), nil
}

// parseGoldenManifest 解析样本清单；未知字段、空名称、结构化内容等损坏都报错。
func parseGoldenManifest(data []byte) (goldenManifest, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)

	var m goldenManifest
	if err := dec.Decode(&m); err != nil {
		if errors.Is(err, io.EOF) {
			return goldenManifest{}, errors.New("golden manifest is empty")
		}
		return goldenManifest{}, fmt.Errorf("decode golden manifest: %w", err)
	}
	if m.Name == "" {
		return goldenManifest{}, errors.New("golden manifest has no case name")
	}
	if len(m.Entries) == 0 {
		return goldenManifest{}, fmt.Errorf("golden manifest %q has no entries", m.Name)
	}
	for i, e := range m.Entries {
		if e.Name == "" {
			return goldenManifest{}, fmt.Errorf("golden manifest %q entry %d has no name", m.Name, i)
		}
	}

	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return goldenManifest{}, fmt.Errorf("golden manifest %q must hold exactly one document", m.Name)
	}
	return m, nil
}

// readGoldenManifest 读取样本清单。
func readGoldenManifest(path string) (goldenManifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return goldenManifest{}, fmt.Errorf("read golden manifest: %w", err)
	}
	m, err := parseGoldenManifest(data)
	if err != nil {
		return goldenManifest{}, fmt.Errorf("%s: %w", path, err)
	}
	return m, nil
}

// writeGoldenManifest 写入样本清单，目录不存在时一并创建。
func writeGoldenManifest(path string, m goldenManifest) error {
	data, err := encodeGoldenManifest(m)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create golden directory: %w", err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("write golden manifest: %w", err)
	}
	return nil
}

// diffGoldenEntries 按位置比较条目清单，返回全部差异。
// 条目的位置或顺序不同算差异；位置相同的条目再比内容，同名条目也逐个比。
func diffGoldenEntries(got, want []goldenEntry) []string {
	var diffs []string
	if !slices.EqualFunc(got, want, func(a, b goldenEntry) bool { return a.Name == b.Name }) {
		diffs = append(diffs, fmt.Sprintf("entry list: got %q, want %q", entryNames(got), entryNames(want)))
	}
	for i := 0; i < len(got) && i < len(want); i++ {
		if got[i].Name != want[i].Name || got[i].Content == want[i].Content {
			continue
		}
		pos := firstDiffByte(string(got[i].Content), string(want[i].Content))
		diffs = append(diffs, fmt.Sprintf("entry %d (%s): first difference at line %d: got %s, want %s (got %d bytes, want %d bytes)",
			i, want[i].Name, lineNumber(string(want[i].Content), pos),
			lineText(string(got[i].Content), pos), lineText(string(want[i].Content), pos),
			len(got[i].Content), len(want[i].Content)))
	}
	return diffs
}

// firstDiffByte 返回第一个不同字节的偏移；较短一方先结束时返回它的长度。
func firstDiffByte(a, b string) int {
	n := min(len(a), len(b))
	for i := range n {
		if a[i] != b[i] {
			return i
		}
	}
	return n
}

// lineNumber 返回偏移 pos 所在的行号，从 1 开始。
func lineNumber(s string, pos int) int {
	return strings.Count(s[:min(pos, len(s))], "\n") + 1
}

// lineText 返回偏移 pos 所在那一行的文本；pos 超出内容时返回 end of content。
func lineText(s string, pos int) string {
	if pos >= len(s) {
		return "end of content"
	}
	start := strings.LastIndexByte(s[:pos], '\n') + 1
	end := strings.IndexByte(s[start:], '\n')
	if end < 0 {
		return strconv.Quote(s[start:])
	}
	return strconv.Quote(s[start : start+end])
}

func entryNames(entries []goldenEntry) []string {
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = string(e.Name)
	}
	return names
}

// unzipGolden 按归档顺序读出全部条目，同名条目不合并；条目读完为止，CRC 不符时报错。
func unzipGolden(data []byte) ([]goldenEntry, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("open export zip: %w", err)
	}
	entries := make([]goldenEntry, 0, len(zr.File))
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("open zip entry %q: %w", f.Name, err)
		}
		content, err := io.ReadAll(rc)
		if closeErr := rc.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return nil, fmt.Errorf("read zip entry %q: %w", f.Name, err)
		}
		entries = append(entries, goldenEntry{Name: goldenContent(f.Name), Content: goldenContent(content)})
	}
	return entries, nil
}

// readGoldenZip 解包导出的 ZIP；打不开或读不出时让测试失败。
func readGoldenZip(t *testing.T, data []byte) []goldenEntry {
	t.Helper()
	entries, err := unzipGolden(data)
	require.NoError(t, err)
	return entries
}
