// SPDX-License-Identifier: AGPL-3.0-only

// Command tokenhaus runs the Tokenhaus service.
package main

import (
	"log/slog"
	"os"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	logger.Info("tokenhaus starting", "status", "pre-alpha, nothing to serve yet")
}
