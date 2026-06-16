package scan

import (
	"bufio"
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
	StakeGraphQLURL         string
	StakeGraphQLEnabled     bool
	StakeSportSlugs         []string
	StakePollSeconds        int
	StakePollFixtureTimeout time.Duration
	StakeRequestTimeout     time.Duration
	Bankroll                float64
	MinEdgePct              float64
	ExchangeRateURL         string
	ExchangeRateTimeout     time.Duration
	ExchangeRateFallback    float64
	ChromeCDPURL            string
	BetSlipDriver           string
	FixtureRaybetJSON       string
	FixtureStakeJSON        string
	AllowedTimeDiffMinutes  int
	AutoLoadAssetsOnStartup bool
	AutoCollectOnStartup    bool
	AutoRebuildOnStartup    bool
}

func LoadConfig() Config {
	loadDotEnv(".env")

	return Config{
		Addr:                    env("SCAN_ADDR", "127.0.0.1:8787"),
		DBPath:                  env("SCAN_DB_PATH", filepath.Join("data", "scan.db")),
		ExportJSONPath:          env("BZH_EXPORT_JSON_PATH", filepath.Join("data", "bzh-standardization-production.json")),
		RaybetAPIBases:          splitCSV(env("RAYBET_API_BASES", env("MVP_RAYBET_API_BASE_URLS", "https://incpgameinfo.esportsworldlink.com/v2,https://ydinfo.esportsgameinforay.com/v2,https://cfinfo.365raylinks.com/v2"))),
		RaybetOrigin:            env("RAYBET_ORIGIN", env("MVP_RAYBET_ORIGIN", "https://www.ray003.com")),
		RaybetWSSURL:            env("RAYBET_WSS_URL", "wss://incpsocket.esportsworldlink.com/socketcluster/"),
		RaybetWSSSubscribeTpl:   env("RAYBET_WSS_SUBSCRIBE_TEMPLATE", `{"action":"subscribe","match_id":"{{match_id}}","odds_ids":[{{odds_ids}}]}`),
		RaybetWSSPingSeconds:    envInt("RAYBET_WSS_PING_SECONDS", 20),
		RaybetMaxPages:          envInt("RAYBET_MAX_PAGES", envInt("MVP_RAYBET_MAX_PAGES", 200)),
		RaybetRequestTimeout:    time.Duration(envInt("RAYBET_TIMEOUT_SECONDS", envInt("MVP_RAYBET_TIMEOUT_SECONDS", 20))) * time.Second,
		StakeAPIKey:             env("STAKE_API_KEY", env("MVP_STAKE_API", "")),
		StakeOddsDataBase:       strings.TrimRight(env("STAKE_ODDS_DATA_BASE", "https://odds-data.stake.com"), "/"),
		StakeGraphQLURL:         env("STAKE_GRAPHQL_URL", "https://stake.com/_api/graphql"),
		StakeGraphQLEnabled:     envBool("STAKE_GRAPHQL_EXACT_IDS", true),
		StakeSportSlugs:         splitCSV(env("STAKE_SPORT_SLUGS", "")),
		StakePollSeconds:        envInt("STAKE_POLL_SECONDS", 3),
		StakePollFixtureTimeout: time.Duration(envInt("STAKE_POLL_FIXTURE_TIMEOUT_SECONDS", 5)) * time.Second,
		StakeRequestTimeout:     time.Duration(envInt("STAKE_TIMEOUT_SECONDS", 20)) * time.Second,
		Bankroll:                envFloat("SCAN_BANKROLL", 1000),
		MinEdgePct:              envFloat("SCAN_MIN_EDGE_PCT", 0),
		ExchangeRateURL:         env("SCAN_USDT_CNY_URL", "https://freecurrencyrates.com/api/action.php?s=fcr&iso=USDT-CNY&f=USD&v=1&do=cvals&ln=zh-hans"),
		ExchangeRateTimeout:     time.Duration(envInt("SCAN_EXCHANGE_RATE_TIMEOUT_SECONDS", 8)) * time.Second,
		ExchangeRateFallback:    envFloat("SCAN_USDT_CNY_FALLBACK", 6.76),
		ChromeCDPURL:            strings.TrimRight(env("SCAN_CHROME_CDP_URL", env("CHROME_CDP_URL", "http://127.0.0.1:9222")), "/"),
		BetSlipDriver:           normalizeBetSlipDriver(env("SCAN_BETSLIP_DRIVER", "cdp")),
		FixtureRaybetJSON:       env("SCAN_FIXTURE_RAYBET_JSON", ""),
		FixtureStakeJSON:        env("SCAN_FIXTURE_STAKE_JSON", ""),
		AllowedTimeDiffMinutes:  envInt("SCAN_ALLOWED_TIME_DIFF_MINUTES", 24*60),
		AutoLoadAssetsOnStartup: envBool("SCAN_AUTO_LOAD_ASSETS", true),
		AutoCollectOnStartup:    envBool("SCAN_AUTO_COLLECT", false),
		AutoRebuildOnStartup:    envBool("SCAN_AUTO_REBUILD", false),
	}
}

const (
	betSlipDriverAuto        = "auto"
	betSlipDriverCDP         = "cdp"
	betSlipDriverAppleScript = "applescript"
)

func normalizeBetSlipDriver(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case betSlipDriverAuto:
		return betSlipDriverAuto
	case betSlipDriverAppleScript, "apple", "osa", "osascript":
		return betSlipDriverAppleScript
	default:
		return betSlipDriverCDP
	}
}

func loadDotEnv(path string) {
	file, err := os.Open(path)
	if err != nil {
		return
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		key, value, ok := parseDotEnvLine(scanner.Text())
		if !ok {
			continue
		}
		if _, exists := os.LookupEnv(key); !exists {
			_ = os.Setenv(key, value)
		}
	}
}

func parseDotEnvLine(line string) (string, string, bool) {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return "", "", false
	}
	line = strings.TrimPrefix(line, "export ")
	parts := strings.SplitN(line, "=", 2)
	if len(parts) != 2 {
		return "", "", false
	}
	key := strings.TrimSpace(parts[0])
	if key == "" {
		return "", "", false
	}
	value := strings.TrimSpace(parts[1])
	if idx := strings.Index(value, " #"); idx >= 0 {
		value = strings.TrimSpace(value[:idx])
	}
	if len(value) >= 2 {
		quote := value[0]
		if (quote == '"' || quote == '\'') && value[len(value)-1] == quote {
			value = value[1 : len(value)-1]
		}
	}
	return key, value, true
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
