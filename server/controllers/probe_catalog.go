package controllers

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"sort"
	"time"

	"MSMP/server/clustering"
	"MSMP/server/plugins"
	"MSMP/server/probecatalog"
)

type probeManifestReport struct {
	probecatalog.ManifestResult
	Source string `json:"source"`
}

var probeCatalogReport []probeManifestReport
var probeCatalogDigest string

func loadProbeCatalog(reg *plugins.Registry) {
	probeCatalogReport = make([]probeManifestReport, 0)
	builtin, problems := probecatalog.LoadWithReport(reg, probecatalog.Builtins())
	for _, entry := range builtin {
		probeCatalogReport = append(probeCatalogReport, probeManifestReport{ManifestResult: entry, Source: "builtin"})
	}
	for _, err := range problems {
		log.Printf("built-in probe manifest: %v", err)
	}
	if dir := os.Getenv("MSMP_PROBE_CATALOG_DIR"); dir != "" {
		external, problems := probecatalog.LoadWithReport(reg, os.DirFS(dir))
		for _, entry := range external {
			probeCatalogReport = append(probeCatalogReport, probeManifestReport{ManifestResult: entry, Source: "external"})
		}
		for _, err := range problems {
			log.Printf("external probe manifest: %v", err)
		}
	}
	active := make([]string, 0)
	for _, entry := range probeCatalogReport {
		if entry.Digest != "" {
			active = append(active, entry.ID+":"+entry.Digest)
		}
	}
	for _, plugin := range reg.List() {
		if plugin.Type == plugins.PluginTypeProbe {
			meta, _ := json.Marshal(plugin)
			active = append(active, string(meta))
		}
	}
	sort.Strings(active)
	data, _ := json.Marshal(active)
	probeCatalogDigest = fmt.Sprintf("%x", sha256.Sum256(data))
}

func ProbeCatalogDigest() string {
	return probeCatalogDigest
}

func ProbeCatalogDiagnosticsHandler(w http.ResponseWriter, r *http.Request, state *clustering.ClusterState) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		cronError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"digest": probeCatalogDigest, "manifests": probeCatalogReport, "nodes": state.ProbeCatalogNodes(time.Now()),
	})
}
