package service

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/language"
)

// Content rating normalization and ceiling checks mirrored from Silo Core's
// internal/access/rating.go so Group Gate Pass and maturity guardrails agree
// with Silo Core across every supported country ladder (US MPAA/TV, BBFC, FSK,
// CNC, ACB, Kijkwijzer, Eirin, ICAA, DJCTQ, IGAC, CBFC, INCAA, RTC, KMRB,
// bare ages, country-prefixed forms, "Rated ..." prefixes, and unrated tokens).

const (
	ratingSystemMPAA       = "mpaa"
	ratingSystemUSTV       = "us-tv"
	ratingSystemBBFC       = "bbfc"
	ratingSystemFSK        = "fsk"
	ratingSystemCNC        = "cnc"
	ratingSystemACB        = "acb"
	ratingSystemKijkwijzer = "kijkwijzer"
	ratingSystemEirin      = "eirin"
	ratingSystemICAA       = "icaa"
	ratingSystemDJCTQ      = "djctq"
	ratingSystemIGAC       = "igac"
	ratingSystemCBFC       = "cbfc"
	ratingSystemINCAA      = "incaa"
	ratingSystemRTC        = "rtc"
	ratingSystemKMRB       = "kmrb"
	ratingSystemAge        = "age"
	ratingSystemUnrated    = "unrated"
)

const maxContentRatingAge = 21

var contentRatingLadder = []struct {
	system string
	ages   map[string]int
}{
	{ratingSystemMPAA, map[string]int{
		"G": 0, "PG": 8, "PG13": 13, "R": 17, "NC17": 18,
	}},
	{ratingSystemUSTV, map[string]int{
		"TVY": 0, "TVG": 0, "TVY7": 7, "TVY7FV": 7, "TVPG": 8, "TV14": 14, "TVMA": 17,
	}},
	{ratingSystemBBFC, map[string]int{
		"U": 0, "UC": 0, "PG": 8, "12": 12, "12A": 12, "15": 15, "18": 18, "R18": 18,
	}},
	{ratingSystemFSK, map[string]int{
		"0": 0, "FSK0": 0, "6": 6, "FSK6": 6, "12": 12, "FSK12": 12,
		"16": 16, "FSK16": 16, "18": 18, "FSK18": 18,
	}},
	{ratingSystemCNC, map[string]int{
		"TOUSPUBLICS": 0, "TP": 0, "U": 0, "10": 10, "12": 12, "16": 16, "18": 18,
	}},
	{ratingSystemACB, map[string]int{
		"G": 0, "PG": 8, "M": 15, "MA15": 15, "MA15+": 15,
		"R18": 18, "R18+": 18, "X18": 18, "X18+": 18,
	}},
	{ratingSystemKijkwijzer, map[string]int{
		"AL": 0, "6": 6, "9": 9, "12": 12, "14": 14, "16": 16, "18": 18,
	}},
	{ratingSystemEirin, map[string]int{
		"G": 0, "PG12": 12, "R15": 15, "R15+": 15, "R18+": 18,
	}},
	{ratingSystemICAA, map[string]int{
		"APTA": 0, "TP": 0, "7": 7, "12": 12, "16": 16, "18": 18, "X": 18,
	}},
	{ratingSystemDJCTQ, map[string]int{
		"L": 0, "10": 10, "12": 12, "14": 14, "16": 16, "18": 18,
	}},
	{ratingSystemIGAC, map[string]int{
		"M3": 3, "M6": 6, "M12": 12, "M14": 14, "M16": 16, "M18": 18,
	}},
	{ratingSystemCBFC, map[string]int{
		"U": 0, "UA": 12, "UA7": 7, "UA7+": 7, "UA13": 13, "UA13+": 13, "UA16": 16, "UA16+": 16,
	}},
	{ratingSystemINCAA, map[string]int{
		"ATP": 0, "SAM13": 13, "SAM16": 16, "SAM18": 18,
	}},
	{ratingSystemRTC, map[string]int{
		"AA": 0, "B15": 15,
	}},
	{ratingSystemKMRB, map[string]int{
		"ALL": 0,
	}},
}

var unratedContentTokens = map[string]struct{}{
	"NR":          {},
	"UR":          {},
	"NA":          {},
	"NONE":        {},
	"UNRATED":     {},
	"UNKNOWN":     {},
	"NOTRATED":    {},
	"NOTYETRATED": {},
}

var countryRatingSystems = map[string][]string{
	"US":  {ratingSystemMPAA, ratingSystemUSTV},
	"USA": {ratingSystemMPAA, ratingSystemUSTV},
	"GB":  {ratingSystemBBFC},
	"GBR": {ratingSystemBBFC},
	"UK":  {ratingSystemBBFC},
	"DE":  {ratingSystemFSK},
	"DEU": {ratingSystemFSK},
	"GER": {ratingSystemFSK},
	"FR":  {ratingSystemCNC},
	"FRA": {ratingSystemCNC},
	"AU":  {ratingSystemACB},
	"AUS": {ratingSystemACB},
	"NL":  {ratingSystemKijkwijzer},
	"NLD": {ratingSystemKijkwijzer},
	"JP":  {ratingSystemEirin},
	"JPN": {ratingSystemEirin},
	"ES":  {ratingSystemICAA},
	"ESP": {ratingSystemICAA},
	"BR":  {ratingSystemDJCTQ},
	"BRA": {ratingSystemDJCTQ},
	"PT":  {ratingSystemIGAC},
	"PRT": {ratingSystemIGAC},
	"IN":  {ratingSystemCBFC},
	"IND": {ratingSystemCBFC},
	"AR":  {ratingSystemINCAA},
	"ARG": {ratingSystemINCAA},
	"MX":  {ratingSystemRTC},
	"MEX": {ratingSystemRTC},
	"KR":  {ratingSystemKMRB},
	"KOR": {ratingSystemKMRB},
}

var dashedContentRatingPrefixes = map[string]struct{}{
	"TV": {}, "PG": {}, "NC": {},
}

var usContentRatingLadder = []string{
	"G", "TV-Y", "TV-G",
	"PG", "TV-Y7", "TV-PG",
	"PG-13", "TV-14",
	"R", "NC-17", "TV-MA",
}

type contentRatingEntry struct {
	system string
	age    int
}

var (
	contentRatingIndex    = map[string]contentRatingEntry{}
	contentSystemIndex    = map[string]map[string]int{}
	usContentTierCeilings [4]int
)

func init() {
	for _, table := range contentRatingLadder {
		ages := make(map[string]int, len(table.ages))
		for token, age := range table.ages {
			ages[token] = age
			if _, seen := contentRatingIndex[token]; !seen {
				contentRatingIndex[token] = contentRatingEntry{system: table.system, age: age}
			}
		}
		contentSystemIndex[table.system] = ages
	}
	for _, rating := range usContentRatingLadder {
		_, age, ok := normalizeContentRatingToAge(rating)
		if !ok || age == nil {
			panic("service: US rating ladder entry without an age: " + rating)
		}
		if rank := contentRatingRankForAge(*age); *age > usContentTierCeilings[rank] {
			usContentTierCeilings[rank] = *age
		}
	}
}

func normalizeContentRatingToAge(raw string) (system string, age *int, ok bool) {
	rest, systems := splitContentCountryPrefix(raw)
	if system, age, ok := resolveContentRating(rest, systems, true); ok {
		return system, age, ok
	}
	if rest, systems, cut := cutDashedContentCountryPrefix(raw); cut {
		return resolveContentRating(rest, systems, false)
	}
	return "", nil, false
}

func resolveContentRating(rest string, systems []string, crossSystem bool) (string, *int, bool) {
	for _, token := range contentRatingTokens(rest) {
		if system, age, ok := resolveContentRatingToken(token, systems, crossSystem); ok {
			return system, age, ok
		}
	}
	return "", nil, false
}

func contentRatingTokens(rest string) []string {
	token := canonicalContentRatingToken(rest)
	if token == "" {
		return nil
	}
	stripped, cut := cutContentRatedPrefix(strings.ToUpper(strings.TrimSpace(rest)))
	if !cut {
		return []string{token}
	}
	words := strings.Fields(stripped)
	if len(words) < 2 {
		return []string{token}
	}
	first := canonicalContentRatingToken(words[0])
	if first == "" || first == token {
		return []string{token}
	}
	return []string{token, first}
}

func resolveContentRatingToken(token string, systems []string, crossSystem bool) (string, *int, bool) {
	if _, unrated := unratedContentTokens[token]; unrated {
		return ratingSystemUnrated, nil, true
	}
	for _, candidate := range systems {
		if value, found := contentSystemIndex[candidate][token]; found {
			return candidate, copyIntValue(value), true
		}
	}
	if entry, found := contentRatingIndex[token]; crossSystem && found {
		return entry.system, copyIntValue(entry.age), true
	}
	if value, found := bareContentRatingAge(token); found {
		return ratingSystemAge, copyIntValue(value), true
	}
	return "", nil, false
}

func ageForContentRatingCeiling(ceiling string) (*int, bool) {
	system, age, ok := normalizeContentRatingToAge(ceiling)
	if !ok || age == nil {
		return nil, false
	}
	if system == ratingSystemMPAA || system == ratingSystemUSTV {
		return copyIntValue(usContentTierCeilings[contentRatingRankForAge(*age)]), true
	}
	return age, true
}

func hasContentRatingCeiling(ceiling string) bool {
	return ceiling != ""
}

// contentRatingAllowed matches Silo Core's access.RatingAllowed semantics:
//   - Empty ceiling ("") allows everything.
//   - Any non-empty ceiling that cannot be resolved (including whitespace-only " ")
//     fails closed and blocks everything.
//   - US ceilings admit their entire US tier (e.g. TV-Y7 admits PG/TV-PG at age 8;
//     PG-13 admits TV-14 at age 14; R admits NC-17/TV-MA at age 18).
//   - Non-US ceilings compare against their exact resolved minimum age (e.g. FSK 12 -> 12).
//   - Unrated or unrecognized item ratings fail closed when a ceiling is set.
func contentRatingAllowed(rating, ceiling string) bool {
	if !hasContentRatingCeiling(ceiling) {
		return true
	}
	ceilingAge, ok := ageForContentRatingCeiling(ceiling)
	if !ok {
		return false
	}
	_, ratingAge, ok := normalizeContentRatingToAge(rating)
	if !ok || ratingAge == nil {
		return false
	}
	return *ratingAge <= *ceilingAge
}

func splitContentCountryPrefix(raw string) (string, []string) {
	code, rest, ok := cutContentCountryCode(raw, ":")
	if !ok {
		return strings.TrimSpace(raw), nil
	}
	return rest, countryRatingSystems[code]
}

func cutDashedContentCountryPrefix(raw string) (string, []string, bool) {
	code, rest, ok := cutContentCountryCode(raw, "-")
	if !ok || hasDroppedContentAlphanumeric(rest) {
		return "", nil, false
	}
	if _, rung := dashedContentRatingPrefixes[code]; rung {
		return "", nil, false
	}
	if systems, known := countryRatingSystems[code]; known {
		return rest, systems, true
	}
	if region, err := language.ParseRegion(code); err != nil || !region.IsCountry() {
		return "", nil, false
	}
	return rest, nil, true
}

func cutContentCountryCode(raw, sep string) (code, rest string, ok bool) {
	trimmed := strings.TrimSpace(raw)
	idx := strings.Index(trimmed, sep)
	if idx <= 0 {
		return "", "", false
	}
	code = strings.ToUpper(strings.TrimSpace(trimmed[:idx]))
	if len(code) < 2 || len(code) > 3 || !isASCIIAlpha(code) {
		return "", "", false
	}
	return code, strings.TrimSpace(trimmed[idx+1:]), true
}

func canonicalContentRatingToken(raw string) string {
	value := strings.ToUpper(strings.TrimSpace(raw))
	if rest, cut := cutContentRatedPrefix(value); cut {
		value = rest
	}
	var b strings.Builder
	b.Grow(len(value))
	for _, r := range value {
		switch {
		case r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '+':
			b.WriteRune(r)
		}
	}
	return b.String()
}

func cutContentRatedPrefix(upper string) (string, bool) {
	const prefix = "RATED"
	if !strings.HasPrefix(upper, prefix) {
		return upper, false
	}
	rest := upper[len(prefix):]
	if rest == "" {
		return upper, false
	}
	if next := rest[0]; next >= 'A' && next <= 'Z' {
		return upper, false
	}
	return strings.TrimSpace(rest), true
}

func bareContentRatingAge(token string) (int, bool) {
	digits := strings.TrimSuffix(strings.TrimPrefix(token, "+"), "+")
	if digits == "" || len(digits) > 2 {
		return 0, false
	}
	age, err := strconv.Atoi(digits)
	if err != nil || age > maxContentRatingAge {
		return 0, false
	}
	return age, true
}

func hasDroppedContentAlphanumeric(value string) bool {
	for _, r := range value {
		if r >= utf8.RuneSelf && (unicode.IsLetter(r) || unicode.IsNumber(r)) {
			return true
		}
	}
	return false
}

func isASCIIAlpha(value string) bool {
	for _, r := range value {
		if r < 'A' || r > 'Z' {
			return false
		}
	}
	return len(value) > 0
}

func copyIntValue(v int) *int {
	c := v
	return &c
}

func contentRatingRankForAge(age int) int {
	switch {
	case age <= 0:
		return 0
	case age <= 12:
		return 1
	case age <= 16:
		return 2
	default:
		return 3
	}
}
