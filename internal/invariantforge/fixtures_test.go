package invariantforge

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

const codecSource = `package codec

import "errors"

// Encode escapes separators so fields can be joined with commas.
func Encode(s string) string {
	var out []byte
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '\\':
			out = append(out, '\\', '\\')
		case ',':
			out = append(out, '\\', 'c')
		case '\n':
			out = append(out, '\\', 'n')
		default:
			out = append(out, c)
		}
	}
	return string(out)
}

// Decode reverses Encode.
func Decode(s string) (string, error) {
	var out []byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '\\' {
			out = append(out, c)
			continue
		}
		i++
		if i >= len(s) {
			return "", errors.New("dangling escape")
		}
		switch s[i] {
		case '\\':
			out = append(out, '\\')
		case 'c':
			out = append(out, ',')
		case 'n':
			out = append(out, '\n')
		default:
			return "", errors.New("bad escape")
		}
	}
	return string(out), nil
}
`

const codecTest = `package codec

import "testing"

func TestEncodeBasic(t *testing.T) {
	if got := Encode("a,b"); got != "a\\cb" {
		t.Fatalf("got %q", got)
	}
}

func TestDecodeBasic(t *testing.T) {
	got, err := Decode("a\\cb")
	if err != nil || got != "a,b" {
		t.Fatalf("got %q, %v", got, err)
	}
}
`

const sorterSource = `package sorter

// SortedCopy returns a sorted copy of xs.
func SortedCopy(xs []int) []int {
	out := make([]int, len(xs))
	copy(out, xs)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j-1] > out[j]; j-- {
			out[j-1], out[j] = out[j], out[j-1]
		}
	}
	return out
}
`

// The example test is deliberately weak: it only checks the length and an
// input that is already sorted, so most mutants survive it.
const sorterTest = `package sorter

import "testing"

func TestSortedCopyKeepsLength(t *testing.T) {
	got := SortedCopy([]int{1, 2, 3})
	if len(got) != 3 || got[0] != 1 {
		t.Fatalf("got %v", got)
	}
}
`

// writeFixture creates a Go module in a temp dir and returns its root.
func writeFixture(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	base := map[string]string{"go.mod": "module fixture\n\ngo 1.21\n"}
	for k, v := range files {
		base[k] = v
	}
	for name, content := range base {
		p := filepath.Join(root, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte(content), 0o644))
	}
	return root
}

func codecFixture(t *testing.T) string {
	return writeFixture(t, map[string]string{"codec/codec.go": codecSource, "codec/codec_test.go": codecTest})
}

func sorterFixture(t *testing.T, source string) string {
	return writeFixture(t, map[string]string{"sorter/sorter.go": source, "sorter/sorter_test.go": sorterTest})
}

func gitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
}

// snapshot returns every file under root (outside .atlas) with its content,
// to prove a run did not modify the project.
func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	require.NoError(t, filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		if d.IsDir() {
			if rel == ".atlas" || rel == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		data, err := os.ReadFile(p)
		out[filepath.ToSlash(rel)] = string(data)
		return err
	}))
	return out
}

func kindsOf(t *testing.T, rep *Report, fn string) map[InvariantKind]InvariantRecord {
	t.Helper()
	out := map[InvariantKind]InvariantRecord{}
	for _, f := range rep.Functions {
		if f.Function == fn {
			for _, inv := range f.Invariants {
				out[inv.Kind] = inv
			}
		}
	}
	return out
}

func funcResult(t *testing.T, rep *Report, fn string) FunctionResult {
	t.Helper()
	for _, f := range rep.Functions {
		if f.Function == fn {
			return f
		}
	}
	require.Failf(t, "function not in report", "%s", fn)
	return FunctionResult{}
}
