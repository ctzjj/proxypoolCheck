package app

import (
	"log"
	"strings"

	mlog "github.com/metacubex/mihomo/log"
	"github.com/ssrlive/proxypoolCheck/config"
)

// applyMetaLogLevel routes the proxy core's own log stream.
//
// The core logs per-node diagnostics such as "wrong clientFingerprint" or
// "XTLS Vision server responded unknown UUID" straight to stderr. During a
// health check over thousands of free nodes that becomes pure noise, and the
// same condition is already reported by our own checker in aggregated form.
func applyMetaLogLevel() {
	name := strings.ToLower(strings.TrimSpace(config.Config.MetaLogLevel))
	level, ok := mlog.LogLevelMapping[name]
	if !ok {
		log.Printf("unknown meta_log_level %q, falling back to silent", name)
		level = mlog.SILENT
	}
	mlog.SetLevel(level)
}
