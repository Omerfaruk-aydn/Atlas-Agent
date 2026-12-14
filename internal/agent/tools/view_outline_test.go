package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestViewOutlineModeAcrossLanguagesAndFallback(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	goSrc := "package demo\n\nimport \"fmt\"\n\ntype Config struct {\n\tName string\n\tPort int\n}\n\nfunc (c Config) Start() error {\n\tfmt.Println(c.Name)\n" + strings.Repeat("\t// body filler line\n", 40) + "\treturn nil\n}\n"
	goFile := filepath.Join(dir, "server.go")
	require.NoError(t, os.WriteFile(goFile, []byte(goSrc), 0o644))

	tsSrc := "export interface Options {\n  port: number;\n}\nexport class Service {\n  async run(cfg: Options): Promise<void> {\n" + strings.Repeat("    console.log(cfg.port);\n", 30) + "  }\n}\n"
	tsFile := filepath.Join(dir, "service.ts")
	require.NoError(t, os.WriteFile(tsFile, []byte(tsSrc), 0o644))

	pyFile := filepath.Join(dir, "worker.py")
	require.NoError(t, os.WriteFile(pyFile, []byte("class Worker:\n    def execute(self, job):\n        return job\n\nasync def main():\n    return 0\n"), 0o644))

	rsFile := filepath.Join(dir, "engine.rs")
	require.NoError(t, os.WriteFile(rsFile, []byte("pub struct Engine {\n    id: u32,\n}\nimpl Engine {\n    pub fn run(&self) {\n        println!(\"{}\", self.id);\n    }\n}\n"), 0o644))

	mdFile := filepath.Join(dir, "README.md")
	require.NoError(t, os.WriteFile(mdFile, []byte("# Title\nIntro\n## Setup\nSteps\n```go\n# inside code fence ignored\n```\n"), 0o644))

	txtFile := filepath.Join(dir, "notes.txt")
	require.NoError(t, os.WriteFile(txtFile, []byte("plain line 1\nplain line 2\n"), 0o644))

	tool := newViewToolForTest(dir)
	ctx := context.WithValue(t.Context(), SessionIDContextKey, "outline-sess")

	goOut := runViewTool(t, tool, ctx, ViewParams{FilePath: goFile, Outline: true})
	require.False(t, goOut.IsError)
	require.Contains(t, goOut.Content, `outline="true"`)
	require.Contains(t, goOut.Content, "type struct Config")
	require.Contains(t, goOut.Content, "func (c Config) Start() error")
	require.NotContains(t, goOut.Content, "body filler line")
	require.Less(t, len(goOut.Content), len(goSrc)/2)

	tsOut := runViewTool(t, tool, ctx, ViewParams{FilePath: tsFile, Outline: true})
	require.Contains(t, tsOut.Content, "export interface Options")
	require.Contains(t, tsOut.Content, "export class Service")
	require.Contains(t, tsOut.Content, "async run(cfg: Options)")
	require.NotContains(t, tsOut.Content, "console.log")

	pyOut := runViewTool(t, tool, ctx, ViewParams{FilePath: pyFile, Outline: true})
	require.Contains(t, pyOut.Content, "class Worker")
	require.Contains(t, pyOut.Content, "def execute(self, job)")
	require.Contains(t, pyOut.Content, "async def main()")

	rsOut := runViewTool(t, tool, ctx, ViewParams{FilePath: rsFile, Outline: true})
	require.Contains(t, rsOut.Content, "pub struct Engine")
	require.Contains(t, rsOut.Content, "pub fn run(&self)")

	mdOut := runViewTool(t, tool, ctx, ViewParams{FilePath: mdFile, Outline: true})
	require.Contains(t, mdOut.Content, "# Title")
	require.Contains(t, mdOut.Content, "## Setup")
	require.NotContains(t, mdOut.Content, "inside code fence ignored")

	// Unsupported file types fall back cleanly to normal view.
	txtOut := runViewTool(t, tool, ctx, ViewParams{FilePath: txtFile, Outline: true})
	require.False(t, txtOut.IsError)
	require.Contains(t, txtOut.Content, "plain line 1")
	require.NotContains(t, txtOut.Content, `outline="true"`)
}
