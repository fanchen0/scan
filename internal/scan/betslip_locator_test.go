package scan

import "testing"

func TestBetSlipMarketFamilySeparatesCommonMarkets(t *testing.T) {
	tests := []struct {
		name   string
		market RawMarket
		want   string
	}{
		{
			name: "map handicap",
			market: RawMarket{
				DisplayMarket:      "Map Handicap / Team Falcons +1.5",
				RawMarketSignature: "CS2|Map Handicap|variant,way",
				LineKey:            "+1.5",
			},
			want: betSlipFamilyMapHandicap,
		},
		{
			name: "kill handicap",
			market: RawMarket{
				DisplayMarket:      "Kill Handicap / Galions 17.5",
				RawMarketSignature: "LOL|Kill Handicap|handicap",
				LineKey:            "+17.5",
			},
			want: betSlipFamilyKillHandicap,
		},
		{
			name: "total maps",
			market: RawMarket{
				DisplayMarket:      "Total Maps / Under 3.5",
				RawMarketSignature: "LOL|Total Maps|threshold",
			},
			want: betSlipFamilyTotalMaps,
		},
		{
			name: "total rounds",
			market: RawMarket{
				DisplayMarket:      "Total Rounds / Over 54.5",
				RawMarketSignature: "CS2|Total Rounds|threshold",
			},
			want: betSlipFamilyTotalRounds,
		},
		{
			name: "objective",
			market: RawMarket{
				DisplayMarket:      "Map 1 - 1st Baron / Galions",
				RawMarketSignature: "LOL|Map 1 - 1st Baron|map",
			},
			want: betSlipFamilyFirstBaron,
		},
		{
			name: "first blood",
			market: RawMarket{
				DisplayMarket:      "Map 1 - 1st Blood / G2 Esports",
				RawMarketSignature: "LOL|Map 1 - 1st Blood|map",
			},
			want: betSlipFamilyFirstBlood,
		},
		{
			name: "odd even kills",
			market: RawMarket{
				DisplayMarket:      "Map 1 - Odd/Even Kills / Even",
				RawMarketSignature: "CS2|Map 1 - Odd/Even Kills|map",
			},
			want: betSlipFamilyOddEvenKills,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := betSlipMarketFamily(tt.market); got != tt.want {
				t.Fatalf("family=%q want %q", got, tt.want)
			}
		})
	}
}
