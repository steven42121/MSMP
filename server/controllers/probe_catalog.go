package controllers

import (
	"log"
	"os"

	"MSMP/server/plugins"
	"MSMP/server/probecatalog"
)

func loadProbeCatalog(reg *plugins.Registry) {
	for _, err := range probecatalog.Load(reg, probecatalog.Builtins()) {
		log.Printf("built-in probe manifest: %v", err)
	}
	if dir := os.Getenv("MSMP_PROBE_CATALOG_DIR"); dir != "" {
		for _, err := range probecatalog.Load(reg, os.DirFS(dir)) {
			log.Printf("external probe manifest: %v", err)
		}
	}
}
