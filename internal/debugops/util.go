package debugops

import (
	"errors"
	"io"
	"os"
	"time"
)

func timeNow() time.Time { return time.Now() }

// readBoundedFile reads at most limit bytes from path and errors when the
// file exceeds the limit.
func readBoundedFile(path string, limit int) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if limit <= 0 {
		limit = MaxAnalysisInput
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, errTooLarge
	}
	return data, nil
}

var errTooLarge = errors.New("file exceeds the configured size limit")
