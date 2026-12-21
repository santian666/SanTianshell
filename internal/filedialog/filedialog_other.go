//go:build !windows

package filedialog

import (
	"context"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// RunHelperIfRequested is a no-op on non-Windows platforms.
func RunHelperIfRequested(args []string) bool {
	return false
}

func toWailsFilters(filters []FileFilter) []wailsruntime.FileFilter {
	if len(filters) == 0 {
		return nil
	}
	out := make([]wailsruntime.FileFilter, len(filters))
	for i, f := range filters {
		out[i] = wailsruntime.FileFilter{
			DisplayName: f.DisplayName,
			Pattern:     f.Pattern,
		}
	}
	return out
}

func OpenFile(ctx context.Context, opts OpenOptions) (string, error) {
	return wailsruntime.OpenFileDialog(ctx, wailsruntime.OpenDialogOptions{
		Title:            opts.Title,
		DefaultDirectory: opts.DefaultDirectory,
		DefaultFilename:  opts.DefaultFilename,
		Filters:          toWailsFilters(opts.Filters),
	})
}

func OpenMultipleFiles(ctx context.Context, opts OpenOptions) ([]string, error) {
	return wailsruntime.OpenMultipleFilesDialog(ctx, wailsruntime.OpenDialogOptions{
		Title:            opts.Title,
		DefaultDirectory: opts.DefaultDirectory,
		DefaultFilename:  opts.DefaultFilename,
		Filters:          toWailsFilters(opts.Filters),
	})
}

func OpenDirectory(ctx context.Context, opts OpenOptions) (string, error) {
	return wailsruntime.OpenDirectoryDialog(ctx, wailsruntime.OpenDialogOptions{
		Title:            opts.Title,
		DefaultDirectory: opts.DefaultDirectory,
		DefaultFilename:  opts.DefaultFilename,
	})
}

func SaveFile(ctx context.Context, opts SaveOptions) (string, error) {
	return wailsruntime.SaveFileDialog(ctx, wailsruntime.SaveDialogOptions{
		Title:                opts.Title,
		DefaultDirectory:     opts.DefaultDirectory,
		DefaultFilename:      opts.DefaultFilename,
		Filters:              toWailsFilters(opts.Filters),
		CanCreateDirectories: true,
	})
}
