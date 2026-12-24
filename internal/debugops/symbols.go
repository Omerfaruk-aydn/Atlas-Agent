package debugops

import (
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/binsym"
)

func parseAddressToken(token string) (uint64, bool) {
	return binsym.ParseAddressToken(token)
}

func shortenOneFile(file, root string) string {
	if file == "" || root == "" {
		return file
	}
	if rel, ok := workspaceRelative(root, file); ok {
		return rel
	}
	return file
}

// ResolvedFrame and SymbolizationResult are shared with the native debugger
// through internal/binsym; aliases keep the debug lab's public shape stable.
type (
	ResolvedFrame       = binsym.ResolvedFrame
	SymbolizationResult = binsym.SymbolizationResult
	BinarySymbolizer    = binsym.BinarySymbolizer
)

// OpenBinarySymbolizer opens and inspects a binary image for symbolization.
func OpenBinarySymbolizer(path string) (*BinarySymbolizer, error) {
	return binsym.OpenBinarySymbolizer(path)
}

// SymbolizeAddresses resolves address tokens against one binary and applies
// workspace-relative file shortening and project markers.
func SymbolizeAddresses(path string, root string, tokens []string, base uint64) (SymbolizationResult, error) {
	res, err := binsym.SymbolizeAddresses(path, tokens, base)
	if err != nil {
		return res, err
	}
	for i := range res.Frames {
		res.Frames[i].File = shortenOneFile(res.Frames[i].File, root)
		res.Frames[i].Project = frameIsProject(res.Frames[i].File, root)
	}
	return res, nil
}
