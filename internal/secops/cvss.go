package secops

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// CVSSResult holds the parsed base metrics and computed base score of a
// CVSS 3.1 vector.
type CVSSResult struct {
	Vector string  `json:"vector"`
	Score  float64 `json:"score"`
	Rating string  `json:"rating"`
}

var cvssMetricValues = map[string]map[string]float64{
	"AV": {"N": 0.85, "A": 0.62, "L": 0.55, "P": 0.2},
	"AC": {"L": 0.77, "H": 0.44},
	"UI": {"N": 0.85, "R": 0.62},
	"C":  {"H": 0.56, "L": 0.22, "N": 0.0},
	"I":  {"H": 0.56, "L": 0.22, "N": 0.0},
	"A":  {"H": 0.56, "L": 0.22, "N": 0.0},
}

// ParseCVSS parses a CVSS 3.1 base vector (for example
// CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H) and computes its base
// score and qualitative rating. Temporal and environmental metrics are
// accepted syntactically but ignored in the base score.
func ParseCVSS(vector string) (CVSSResult, error) {
	raw := strings.TrimSpace(vector)
	if raw == "" {
		return CVSSResult{}, fmt.Errorf("cvss vector is empty")
	}
	parts := strings.Split(raw, "/")
	prefix := strings.ToUpper(parts[0])
	if prefix != "CVSS:3.1" && prefix != "CVSS:3.0" {
		return CVSSResult{}, fmt.Errorf("cvss vector must start with CVSS:3.1/")
	}
	metrics := map[string]string{}
	for _, part := range parts[1:] {
		key, value, ok := strings.Cut(part, ":")
		if !ok {
			return CVSSResult{}, fmt.Errorf("invalid cvss metric %q", part)
		}
		key = strings.ToUpper(strings.TrimSpace(key))
		value = strings.ToUpper(strings.TrimSpace(value))
		if key == "" || value == "" {
			return CVSSResult{}, fmt.Errorf("invalid cvss metric %q", part)
		}
		if _, dup := metrics[key]; dup {
			return CVSSResult{}, fmt.Errorf("duplicate cvss metric %s", key)
		}
		metrics[key] = value
	}
	required := []string{"AV", "AC", "PR", "UI", "S", "C", "I", "A"}
	for _, key := range required {
		value, exists := metrics[key]
		if !exists {
			return CVSSResult{}, fmt.Errorf("cvss vector is missing %s", key)
		}
		if key == "PR" {
			if value != "N" && value != "L" && value != "H" {
				return CVSSResult{}, fmt.Errorf("invalid cvss PR value %q", value)
			}
			continue
		}
		if key == "S" {
			if value != "U" && value != "C" {
				return CVSSResult{}, fmt.Errorf("invalid cvss S value %q", value)
			}
			continue
		}
		if _, ok := cvssMetricValues[key][value]; !ok {
			return CVSSResult{}, fmt.Errorf("invalid cvss %s value %q", key, value)
		}
	}
	scopeChanged := metrics["S"] == "C"
	prTable := map[string]map[string]float64{
		"U": {"N": 0.85, "L": 0.62, "H": 0.27},
		"C": {"N": 0.85, "L": 0.68, "H": 0.50},
	}
	pr := prTable[metrics["S"]][metrics["PR"]]
	av := cvssMetricValues["AV"][metrics["AV"]]
	ac := cvssMetricValues["AC"][metrics["AC"]]
	ui := cvssMetricValues["UI"][metrics["UI"]]
	conf := cvssMetricValues["C"][metrics["C"]]
	integ := cvssMetricValues["I"][metrics["I"]]
	avail := cvssMetricValues["A"][metrics["A"]]

	iss := 1 - (1-conf)*(1-integ)*(1-avail)
	var impact float64
	if scopeChanged {
		impact = 7.52*(iss-0.029) - 3.25*math.Pow(iss-0.02, 15)
	} else {
		impact = 6.42 * iss
	}
	exploitability := 8.22 * av * ac * pr * ui
	var score float64
	if impact > 0 {
		if scopeChanged {
			score = math.Min(1.08*(impact+exploitability), 10)
		} else {
			score = math.Min(impact+exploitability, 10)
		}
		score = math.Ceil(score*10-1e-9) / 10
	}
	rating := "None"
	switch {
	case score >= 9.0:
		rating = "Critical"
	case score >= 7.0:
		rating = "High"
	case score >= 4.0:
		rating = "Medium"
	case score > 0:
		rating = "Low"
	}
	return CVSSResult{
		Vector: "CVSS:3.1/" + strings.Join(parts[1:], "/"),
		Score:  score,
		Rating: rating,
	}, nil
}

// SeverityFromCVSS maps a base score to an Atlas severity.
func SeverityFromCVSS(score float64) Severity {
	switch {
	case score >= 9.0:
		return SeverityCritical
	case score >= 7.0:
		return SeverityHigh
	case score >= 4.0:
		return SeverityMedium
	case score > 0:
		return SeverityLow
	default:
		return SeverityInfo
	}
}

// FormatCVSS returns a compact "9.8 (Critical)" label.
func FormatCVSS(result CVSSResult) string {
	return strconv.FormatFloat(result.Score, 'f', 1, 64) + " (" + result.Rating + ")"
}
