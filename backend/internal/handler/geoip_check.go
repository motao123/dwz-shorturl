package handler

import (
	"os"
	"strings"

	"dwz-admin/internal/config"
	"dwz-admin/internal/pkg"

	"github.com/gin-gonic/gin"
)

// GeoIPHandler exposes a one-click GeoIP database health probe (v1.20) so an
// operator can confirm country analytics are actually working without reading
// container logs. Only derived facts are returned (path is fixed/probed by the
// server, never client input).
type GeoIPHandler struct{}

func NewGeoIPHandler() *GeoIPHandler { return &GeoIPHandler{} }

type geoIPProbe struct {
	Ready          bool   `json:"ready"`
	Path           string `json:"path"`
	Exists         bool   `json:"exists"`
	SizeBytes      int64  `json:"size_bytes"`
	ConfiguredPath string `json:"configured_path"`
	SampleIP       string `json:"sample_ip"`
	SampleRegion   string `json:"sample_region"`
	SampleCountry  string `json:"sample_country"`
	Error          string `json:"error,omitempty"`
}

// probeGeoIP checks the configured path first, then the standard locations
// provisioned by the deploy scripts (same order as main.go at boot).
func probeGeoIP(configuredPath string, candidates []string) geoIPProbe {
	configuredPath = strings.TrimSpace(configuredPath)
	out := geoIPProbe{ConfiguredPath: configuredPath, SampleIP: "8.8.8.8"}
	paths := make([]string, 0, len(candidates)+1)
	if configuredPath != "" {
		paths = append(paths, configuredPath)
	}
	for _, p := range candidates {
		dup := false
		for _, existing := range paths {
			if existing == p {
				dup = true
				break
			}
		}
		if !dup {
			paths = append(paths, p)
		}
	}
	for _, p := range paths {
		st, err := os.Stat(p)
		if err != nil || st.IsDir() {
			continue
		}
		out.Path = p
		out.Exists = true
		out.SizeBytes = st.Size()
		geo, err := pkg.NewIp2Region(p)
		if err != nil {
			out.Error = "数据库加载失败：" + err.Error()
			return out
		}
		region, err := geo.Search("8.8.8.8")
		if err != nil {
			out.Error = "样例 IP 查询失败：" + err.Error()
			return out
		}
		out.Ready = true
		out.SampleRegion = region
		out.SampleCountry = pkg.CountryCodeFromRegion(region)
		return out
	}
	out.Error = "未找到 ip2region 数据库（可重启 init 容器自动下载，或在 config.yaml 配置 geoip.db_path）"
	return out
}

// Check reports whether the GeoIP database is present and resolves a sample IP.
func (h *GeoIPHandler) Check(c *gin.Context) {
	configured := ""
	if cfg := config.Get(); cfg != nil {
		configured = cfg.GeoIP.DBPath
	}
	result := probeGeoIP(configured, []string{"/app/data/ip2region.db", "data/ip2region.db"})
	pkg.Success(c, result)
}
