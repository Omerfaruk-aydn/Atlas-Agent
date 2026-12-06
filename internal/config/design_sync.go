package config

import "fmt"

// DesignSyncOptions configures two-way Design Canvas <-> Live Code sync and
// the Chromium-backed Pixel Contract Guard.
type DesignSyncOptions struct {
	// Enabled turns on background design-code sync features when linked.
	Enabled bool `json:"enabled,omitempty" jsonschema:"description=Enable two-way design canvas to source code sync and Pixel Contract Guard,default=true"`
	// WatchIntervalMS sets the file-watcher polling interval in milliseconds.
	WatchIntervalMS int `json:"watch_interval_ms,omitempty" jsonschema:"description=File watcher polling interval in milliseconds,minimum=100,maximum=10000,default=250"`
	// MaxDiffPercent is the default maximum percentage of non-AA differing pixels allowed by Pixel Contract Guard.
	MaxDiffPercent float64 `json:"max_diff_percent,omitempty" jsonschema:"description=Maximum overall percentage of non-anti-aliased differing pixels allowed by Pixel Contract Guard,minimum=0,maximum=100,default=0.5"`
	// MaxRegionDiffPercent is the default maximum percentage of differing pixels allowed in any single region.
	MaxRegionDiffPercent float64 `json:"max_region_diff_percent,omitempty" jsonschema:"description=Maximum percentage of differing pixels allowed in any single viewport region,minimum=0,maximum=100,default=2.0"`
	// PixelDeltaE is the CIEDE2000 perceptual color threshold below which two pixels match.
	PixelDeltaE float64 `json:"pixel_delta_e,omitempty" jsonschema:"description=CIEDE2000 color difference threshold below which pixels are perceptually indistinguishable,minimum=0.1,maximum=50,default=2.5"`
	// IgnoreAntiAliasing skips single-pixel high-contrast anti-aliased edge blends.
	IgnoreAntiAliasing *bool `json:"ignore_anti_aliasing,omitempty" jsonschema:"description=Tolerate single-pixel anti-aliasing noise along high-contrast edges,default=true"`
	// RegionGrid splits each viewport into RegionGrid x RegionGrid cells for per-region reporting.
	RegionGrid int `json:"region_grid,omitempty" jsonschema:"description=Grid divisions per axis for per-region diff reporting,minimum=1,maximum=16,default=4"`
}

// DefaultDesignSyncOptions returns production defaults for DesignSyncOptions.
func DefaultDesignSyncOptions() DesignSyncOptions {
	aa := true
	return DesignSyncOptions{
		Enabled:              true,
		WatchIntervalMS:      250,
		MaxDiffPercent:       0.5,
		MaxRegionDiffPercent: 2.0,
		PixelDeltaE:          2.5,
		IgnoreAntiAliasing:   &aa,
		RegionGrid:           4,
	}
}

// Validate checks bounds on DesignSyncOptions.
func (o DesignSyncOptions) Validate() error {
	if o.WatchIntervalMS != 0 && (o.WatchIntervalMS < 100 || o.WatchIntervalMS > 10000) {
		return fmt.Errorf("design_sync.watch_interval_ms must be between 100 and 10000, got %d", o.WatchIntervalMS)
	}
	if o.MaxDiffPercent < 0 || o.MaxDiffPercent > 100 {
		return fmt.Errorf("design_sync.max_diff_percent must be between 0 and 100, got %v", o.MaxDiffPercent)
	}
	if o.MaxRegionDiffPercent < 0 || o.MaxRegionDiffPercent > 100 {
		return fmt.Errorf("design_sync.max_region_diff_percent must be between 0 and 100, got %v", o.MaxRegionDiffPercent)
	}
	if o.PixelDeltaE < 0 || o.PixelDeltaE > 50 {
		return fmt.Errorf("design_sync.pixel_delta_e must be between 0 and 50, got %v", o.PixelDeltaE)
	}
	if o.RegionGrid < 0 || o.RegionGrid > 16 {
		return fmt.Errorf("design_sync.region_grid must be between 0 and 16, got %d", o.RegionGrid)
	}
	return nil
}
