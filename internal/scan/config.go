package scan

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Addr                    string
	DBPath                  string
	ExportJSONPath          string
	RaybetAPIBases          []string
	RaybetOrigin            string
	RaybetWSSURL            string
	RaybetWSSSubscribeTpl   string
	RaybetWSSPingSeconds    int
	RaybetMaxPages          int
	RaybetRequestTimeout    time.Duration
	StakeAPIKey             string
	StakeOddsDataBase       string
	StakePollSeconds        int
	StakeRequestTimeout     time.Duration
	Bankroll                float64
	MinEdgePct              float64
	FixtureRaybetJSON       string
	FixtureStakeJSON        string
	AllowedTimeDiffMinutes  int
	AutoLoadAssetsOnStartup bool
	AutoCollectOnStartup    bool
	AutoRebuildOnStartup    bool
}

func LoadConfig() Config {
	return Config{
		Addr:                    env("SCAN_ADDR", "127.0.0.1:8787"),
		DBPath:                  env("SCAN_DB_PATH", filepath.Join("data", "scan.db")),
		ExportJSONPath:          env("BZH_EXPORT_JSON_PATH", filepath.Join("data", "bzh-standardization-production.json")),
		RaybetAPIBases:          splitCSV(env("RAYBET_API_BASES", env("MVP_RAYBET_API_BASE_URLS", "https://incpgameinfo.esportsworldlink.com/v2,https://ydinfo.esportsgameinforay.com/v2,https://cfinfo.365raylinks.com/v2"))),
		RaybetOrigin:            env("RAYBET_ORIGIN", env("MVP_RAYBET_ORIGIN", "https://www.ray003.com")),
		RaybetWSSURL:            env("RAYBET_WSS_URL", ""),
		RaybetWSSSubscribeTpl:   env("RAYBET_WSS_SUBSCRIBE_TEMPLATE", `{"action":"subscribe","match_id":"{{match_id}}","odds_ids":[{{odds_ids}}]}`),
		RaybetWSSPingSeconds:    envInt("RAYBET_WSS_PING_SECONDS", 20),
		RaybetMaxPages:          envInt("RAYBET_MAX_PAGES", envInt("MVP_RAYBET_MAX_PAGES", 200)),
		RaybetRequestTimeout:    time.Duration(envInt("RAYBET_TIMEOUT_SECONDS", envInt("MVP_RAYBET_TIMEOUT_SECONDS", 20))) * time.Second,
		StakeAPIKey:             env("STAKE_API_KEY", env("MVP_STAKE_API", "")),
		StakeOddsDataBase:       strings.TrimRight(env("STAKE_ODDS_DATA_BASE", "https://odds-data.stake.com"), "/"),
		StakePollSeconds:        envInt("STAKE_POLL_SECONDS", 3),
		StakeRequestTimeout:     time.Duration(envInt("STAKE_TIMEOUT_SECONDS", 20)) * time.Second,
		Bankroll:                envFloat("SCAN_BANKROLL", 1000),
		MinEdgePct:              envFloat("SCAN_MIN_EDGE_PCT", 0),
		FixtureRaybetJSON:       env("SCAN_FIXTURE_RAYBET_JSON", ""),
		FixtureStakeJSON:        env("SCAN_FIXTURE_STAKE_JSON", ""),
		AllowedTimeDiffMinutes:  envInt("SCAN_ALLOWED_TIME_DIFF_MINUTES", 24*60),
		AutoLoadAssetsOnStartup: envBool("SCAN_AUTO_LOAD_ASSETS", true),
		AutoCollectOnStartup:    envBool("SCAN_AUTO_COLLECT", false),
		AutoRebuildOnStartup:    envBool("SCAN_AUTO_REBUILD", false),
	}
}

func env(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) int {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil {
			return parsed
		}
	}
	return fallback
}

func envFloat(key string, fallback float64) float64 {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if parsed, err := strconv.ParseFloat(v, 64); err == nil {
			return parsed
		}
	}
	return fallback
}

func envBool(key string, fallback bool) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return fallback
	}
}

func splitCSV(value string) []string {
	var out []string
	for _, part := range strings.Split(value, ",") {
		if s := strings.TrimSpace(strings.TrimRight(part, "/")); s != "" {
			out = append(out, s)
		}
	}
	return out
}
