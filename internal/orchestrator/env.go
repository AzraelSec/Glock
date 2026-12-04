package orchestrator

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/AzraelSec/godotenv"
)

// loadEnv reads .env files from execDir and returns environment entries
// as []string in KEY=VAL format. Missing, unreadable, and non-regular
// files are ignored.
//
// Precedence: files are processed in the order given. When the same key
// appears in multiple files, the value from the LAST file wins. The
// returned slice contains exactly one entry per key — deduplication is
// performed automatically by the underlying map. Host values override file
// values, including explicitly empty host values.
func loadEnv(execDir string, filenames []string) []string {
	if len(filenames) == 0 {
		return nil
	}

	envMap := make(map[string]string)
	for _, filename := range filenames {
		for key, value := range readEnvFile(filepath.Join(execDir, filename)) {
			envMap[key] = value
		}
	}
	envSlice := make([]string, 0, len(envMap))
	for k, v := range envMap {
		if host, ok := os.LookupEnv(k); ok {
			v = host
		}
		envSlice = append(envSlice, fmt.Sprintf("%s=%s", k, v))
	}
	slices.Sort(envSlice)
	return envSlice
}

func readEnvFile(path string) map[string]string {
	// Open without waiting for a FIFO writer, then check the opened file
	// itself so replacing a path before open cannot bypass the check.
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	env, err := godotenv.Parse(file)
	if err != nil {
		return nil
	}
	return env
}
