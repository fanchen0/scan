package scan

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"strings"
)

var (
	raybetNumericIDRe = regexp.MustCompile(`^[0-9]{1,32}$`)
	stakeSafeIDRe     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$`)
	stakeSafeRefRe    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:|=+,-]{0,255}$`)
)

func validateRaybetBetSlipRequest(req RaybetBetSlipOpenRequest) error {
	if !raybetNumericIDRe.MatchString(req.ProviderMatchID) {
		return errors.New("invalid raybet match id")
	}
	if !raybetNumericIDRe.MatchString(req.RuntimeRef) {
		return errors.New("invalid raybet odds id")
	}
	return validateBetSlipNumbers(req.Odds, req.BetAmount)
}

func validateStakeBetSlipRequest(req StakeBetSlipOpenRequest) error {
	if !stakeSafeIDRe.MatchString(req.ProviderMatchID) {
		return errors.New("invalid stake fixture id")
	}
	if !stakeSafeRefRe.MatchString(req.RuntimeRef) {
		return errors.New("invalid stake runtime ref")
	}
	return validateBetSlipNumbers(req.Odds, req.BetAmount)
}

func validateBetSlipNumbers(odds, amount float64) error {
	if odds != 0 && !isValidDecimalOdds(odds) {
		return fmt.Errorf("invalid odds override: %s", invalidOddsReason(odds))
	}
	if math.IsNaN(amount) || math.IsInf(amount, 0) {
		return errors.New("invalid bet amount")
	}
	return nil
}

func validateRaybetMatchURL(rawURL, expectedOrigin string) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return err
	}
	origin, err := url.Parse(strings.TrimRight(expectedOrigin, "/"))
	if err != nil {
		return err
	}
	if u.Scheme != "https" || !strings.EqualFold(u.Hostname(), origin.Hostname()) {
		return errors.New("invalid raybet match url origin")
	}
	parts := strings.Split(strings.Trim(u.EscapedPath(), "/"), "/")
	if len(parts) != 2 || parts[0] != "match" {
		return errors.New("invalid raybet match url path")
	}
	matchID, err := url.PathUnescape(parts[1])
	if err != nil || !raybetNumericIDRe.MatchString(matchID) {
		return errors.New("invalid raybet match url match id")
	}
	values := u.Query()
	if len(values) != 1 || !raybetNumericIDRe.MatchString(values.Get("odds_id")) {
		return errors.New("invalid raybet match url odds id")
	}
	return nil
}

func validateStakeMatchURL(rawURL string) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return err
	}
	host := strings.ToLower(u.Hostname())
	if u.Scheme != "https" || (host != "stake.com" && host != "www.stake.com") {
		return errors.New("invalid stake match url origin")
	}
	path := strings.Trim(u.EscapedPath(), "/")
	if !strings.HasPrefix(path, "zh/sports/") && !strings.HasPrefix(path, "sports/") {
		return errors.New("invalid stake match url path")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return errors.New("invalid stake match url extras")
	}
	return nil
}
