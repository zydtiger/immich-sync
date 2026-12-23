package immichsync

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"syscall"
)

// StatVolume returns filesystem capacity and device ID for path, and checks
// whether it resides on the same volume as libraryPath (required for hardlinks).
func StatVolume(path string, libraryPath string) (VolumeInfo, error) {
	checkPath := existingAncestor(path)
	var st syscall.Stat_t
	if err := syscall.Stat(checkPath, &st); err != nil {
		return VolumeInfo{}, fmt.Errorf("stat %s: %w", checkPath, err)
	}
	var fs syscall.Statfs_t
	if err := syscall.Statfs(checkPath, &fs); err != nil {
		return VolumeInfo{}, fmt.Errorf("statfs %s: %w", checkPath, err)
	}

	bsize := uint64(fs.Bsize)
	const gib = 1024.0 * 1024.0 * 1024.0
	info := VolumeInfo{
		Path:     path,
		DeviceID: uint64(st.Dev),
		TotalGiB: round2(float64(fs.Blocks*bsize) / gib),
		FreeGiB:  round2(float64(fs.Bfree*bsize) / gib),
		AvailGiB: round2(float64(fs.Bavail*bsize) / gib),
	}

	if libraryPath != "" {
		var libSt syscall.Stat_t
		if err := syscall.Stat(libraryPath, &libSt); err == nil {
			info.SameAsLib = uint64(libSt.Dev) == info.DeviceID
		}
	}
	return info, nil
}

// VerifySameVolume ensures targetDir and libraryPath share the same filesystem
// device so `osxphotos --export-as-hardlink` creates hardlinks instead of copies.
func VerifySameVolume(targetDir, libraryPath string) error {
	targetAncestor := existingAncestor(targetDir)
	var targetSt syscall.Stat_t
	if err := syscall.Stat(targetAncestor, &targetSt); err != nil {
		return fmt.Errorf("stat staging directory %s: %w", targetAncestor, err)
	}
	var libSt syscall.Stat_t
	if err := syscall.Stat(libraryPath, &libSt); err != nil {
		return fmt.Errorf("stat Photos library %s: %w", libraryPath, err)
	}
	if uint64(targetSt.Dev) != uint64(libSt.Dev) {
		return fmt.Errorf("staging directory %s (dev=%d) is not on the same APFS volume as Photos library %s (dev=%d); keep staging under ~/Pictures",
			targetDir, uint64(targetSt.Dev), libraryPath, uint64(libSt.Dev))
	}
	return nil
}

func existingAncestor(p string) string {
	cur := filepath.Clean(p)
	for {
		if _, err := os.Stat(cur); err == nil {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return cur
		}
		cur = parent
	}
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
