package sage

import (
	"embed"
	"io/fs"
	"log/slog"
	"path"
	"slices"
	"strings"
	"sync"
)

// builtinFS holds the persona definitions shipped inside the binary.
//
//go:embed builtin/personas/*.md
var builtinFS embed.FS

var builtinOnce = sync.OnceValue(func() []*Persona {
	entries, err := fs.ReadDir(builtinFS, "builtin/personas")
	if err != nil {
		slog.Error("Failed to read built-in Sage personas", "error", err)
		return nil
	}
	out := make([]*Persona, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), FileExt) {
			continue
		}
		data, err := builtinFS.ReadFile(path.Join("builtin/personas", entry.Name()))
		if err != nil {
			slog.Warn("Skipping unreadable built-in Sage persona", "file", entry.Name(), "error", err)
			continue
		}
		p, err := ParseContent(data)
		if err != nil {
			slog.Warn("Skipping invalid built-in Sage persona", "file", entry.Name(), "error", err)
			continue
		}
		p.Builtin = true
		if err := p.Validate(); err != nil {
			slog.Warn("Skipping invalid built-in Sage persona", "file", entry.Name(), "error", err)
			continue
		}
		out = append(out, p)
	}
	sortPersonas(out)
	return out
})

func sortPersonas(list []*Persona) {
	slices.SortStableFunc(list, func(a, b *Persona) int {
		ao, bo := a.Order, b.Order
		if ao == 0 {
			ao = 1000
		}
		if bo == 0 {
			bo = 1000
		}
		if ao != bo {
			if ao < bo {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
}

// Builtin returns independent copies of the personas shipped with the binary.
func Builtin() []*Persona {
	src := builtinOnce()
	out := make([]*Persona, len(src))
	for i, p := range src {
		cp := *p
		cp.Triggers = slices.Clone(p.Triggers)
		cp.Globs = slices.Clone(p.Globs)
		cp.Evidence = slices.Clone(p.Evidence)
		out[i] = &cp
	}
	return out
}

// BuiltinNames lists the shipped persona names in display order.
func BuiltinNames() []string {
	src := builtinOnce()
	out := make([]string, len(src))
	for i, p := range src {
		out[i] = p.Name
	}
	return out
}
