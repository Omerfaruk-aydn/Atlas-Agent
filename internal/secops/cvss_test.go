package secops

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseCVSS(t *testing.T) {
	t.Parallel()
	cases := []struct {
		vector string
		score  float64
		rating string
	}{
		{"CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H", 9.8, "Critical"},
		{"CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:C/C:H/I:H/A:H", 10.0, "Critical"},
		{"CVSS:3.1/AV:N/AC:L/PR:N/UI:R/S:C/C:L/I:L/A:N", 6.1, "Medium"},
		{"CVSS:3.1/AV:N/AC:L/PR:L/UI:N/S:U/C:H/I:H/A:H", 8.8, "High"},
		{"CVSS:3.1/AV:N/AC:H/PR:N/UI:R/S:U/C:N/I:N/A:L", 3.1, "Low"},
		{"CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:N/I:N/A:N", 0.0, "None"},
	}
	for _, tc := range cases {
		result, err := ParseCVSS(tc.vector)
		require.NoError(t, err, tc.vector)
		require.InDelta(t, tc.score, result.Score, 0.001, tc.vector)
		require.Equal(t, tc.rating, result.Rating, tc.vector)
		require.Equal(t, "CVSS:3.1/"+tc.vector[len("CVSS:3.1/"):], result.Vector)
	}
}

func TestParseCVSSRejectsInvalidVectors(t *testing.T) {
	t.Parallel()
	bad := []string{
		"",
		"AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H",
		"CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H",
		"CVSS:3.1/AV:X/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H",
		"CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H/AV:N",
		"CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:X/C:H/I:H/A:H",
	}
	for _, vector := range bad {
		_, err := ParseCVSS(vector)
		require.Error(t, err, vector)
	}
}

func TestSeverityFromCVSS(t *testing.T) {
	t.Parallel()
	require.Equal(t, SeverityCritical, SeverityFromCVSS(9.8))
	require.Equal(t, SeverityHigh, SeverityFromCVSS(8.1))
	require.Equal(t, SeverityMedium, SeverityFromCVSS(5.3))
	require.Equal(t, SeverityLow, SeverityFromCVSS(2.0))
	require.Equal(t, SeverityInfo, SeverityFromCVSS(0))
}
