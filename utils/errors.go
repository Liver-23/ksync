package utils

import (
	"errors"
	"strings"
)

// IsRetriableBundleError reports whether a block-collector or bundle-download error
// is transient and block-sync can be restarted from the current continuation height.
func IsRetriableBundleError(err error) bool {
	if err == nil {
		return false
	}

	msg := err.Error()
	return strings.Contains(msg, "sha256 checksum") ||
		strings.Contains(msg, "failed to retrieve data from storage provider") ||
		strings.Contains(msg, "failed to get data from finalized bundle") ||
		strings.Contains(msg, "failed to get finalized bundles page") ||
		strings.Contains(msg, "failed to fetch data from url within maximum retry limit")
}

// IsChecksumMismatchError reports whether err is a bundle checksum validation failure.
func IsChecksumMismatchError(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(err.Error(), "sha256 checksum")
}

// IsStorageFetchError reports whether bundle bytes could not be retrieved from storage.
// Checksum mismatches and decompress failures are not treated as storage fetch errors.
func IsStorageFetchError(err error) bool {
	if err == nil || IsChecksumMismatchError(err) {
		return false
	}
	return strings.Contains(err.Error(), "failed to retrieve data from storage provider")
}

// UnwrapRetriableBundleError unwraps one level of "error in block collector" wrapping.
func UnwrapRetriableBundleError(err error) error {
	const prefix = "error in block collector: "
	msg := err.Error()
	if strings.HasPrefix(msg, prefix) {
		return errors.New(strings.TrimPrefix(msg, prefix))
	}
	return err
}
