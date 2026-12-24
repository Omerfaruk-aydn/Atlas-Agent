package model

import (
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/common"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/dialog"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/styles"
	"github.com/stretchr/testify/require"
)

func TestParseSageCommand(t *testing.T) {
	t.Parallel()
	cases := []struct {
		input string
		arg   string
		ok    bool
	}{
		{"/sage", "", true},
		{"/sage on", "on", true},
		{"/sage   off  ", "off", true},
		{"/sage pin design,security", "pin design,security", true},
		{"/sagex", "", false},
		{"hello /sage", "", false},
		{"/sage\n", "", true},
	}
	for _, tc := range cases {
		arg, ok := parseSageCommand(tc.input)
		require.Equal(t, tc.ok, ok, tc.input)
		require.Equal(t, tc.arg, arg, tc.input)
	}
}

func TestSageIsInSlashAndCommandPalette(t *testing.T) {
	sty := styles.AtlasPantera()
	ws := &modelManagementWorkspace{cfg: &config.Config{Options: &config.Options{}}}
	m := &UI{com: &common.Common{Workspace: ws, Styles: &sty}, dialog: dialog.NewOverlay()}

	found := false
	for _, item := range m.slashCommandItems() {
		if item.Name == "/sage" {
			found = true
			_, ok := item.Action.(dialog.ActionToggleSage)
			require.True(t, ok, "/sage must dispatch ActionToggleSage")
		}
	}
	require.True(t, found, "the / popup must list /sage")
}
