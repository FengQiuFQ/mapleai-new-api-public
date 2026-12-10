package modelfingerprint

import (
	"context"
	"crypto/sha256"
	"embed"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	lmfpd "github.com/Ikaleio/dubias/sdk/go"
)

// Both assets belong to the pinned SDK revision. No runtime download or model
// registration changes the detector's candidate set or its calibration.
//
//go:embed data/unified_bank.json data/shared_detector.bin
var detectorAssets embed.FS

var currentDetector = sync.OnceValues(func() (*lmfpd.Detector, error) {
	directory, err := os.MkdirTemp("", "maple-model-detector-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(directory)
	for _, name := range []string{"unified_bank.json", "shared_detector.bin"} {
		data, err := detectorAssets.ReadFile("data/" + name)
		if err != nil {
			return nil, err
		}
		if name == "shared_detector.bin" && fmt.Sprintf("%x", sha256.Sum256(data)) != "0dff1986e7b528e88d5674f4d05c8861cff05c0dabc1a6948966077f6e01a524" {
			return nil, fmt.Errorf("model detector checksum mismatch")
		}
		if err := os.WriteFile(filepath.Join(directory, name), data, 0o600); err != nil {
			return nil, err
		}
	}
	return lmfpd.Load(context.Background(), lmfpd.LoadOptions{Sources: []string{directory}})
})
