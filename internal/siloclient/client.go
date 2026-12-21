package siloclient

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	HeaderActingOnBehalfOf = "X-Silo-Acting-On-Behalf-Of"
	defaultMaxPages        = 50
)

var (
	// ErrPaginationTruncated is returned when Silo still reports has_more=true
	// after exhausting the client's safety page limit.
	ErrPaginationTruncated = errors.New("silo pagination truncated at page safety limit")
	// ErrPaginationCursorLoop is returned when Silo reports has_more=true with
	// an empty, unchanged, or previously seen next_cursor.
	ErrPaginationCursorLoop = errors.New("silo pagination cursor anomaly")
)

// IsPaginationIncomplete reports whether err indicates that a paginated Silo
// listing terminated early due to truncation or cursor anomalies.
func IsPaginationIncomplete(err error) bool {
	return errors.Is(err, ErrPaginationTruncated) || errors.Is(err, ErrPaginationCursorLoop)
}

type pageMeta struct {
	HasMore    bool   `json:"has_more"`
	NextCursor string `json:"next_cursor"`
}

func advancePagination(resource string, pageNum, maxPages int, curCursor string, seen map[string]bool, meta pageMeta) (string, bool, error) {
	if !meta.HasMore {
		return "", true, nil
	}
	next := strings.TrimSpace(meta.NextCursor)
	if next == "" {
		return "", true, fmt.Errorf("%w: %s returned has_more=true with empty next_cursor on page %d", ErrPaginationCursorLoop, resource, pageNum+1)
	}
	if next == curCursor || seen[next] {
		return "", true, fmt.Errorf("%w: %s repeated cursor %q on page %d", ErrPaginationCursorLoop, resource, next, pageNum+1)
	}
	if pageNum+1 >= maxPages {
		return "", true, fmt.Errorf("%w: %s still has more pages after %d pages", ErrPaginationTruncated, resource, maxPages)
	}
	seen[next] = true
	return next, false, nil
}

// Client talks to Silo Server's API v2 using the plugin's least-privilege
// installation credential or legacy scoped key, attaching the delegated actor header.
type Client struct {
	baseURL     string
	apiKey      string
	credentials CredentialProvider
	http        *http.Client
}

func New(baseURL, apiKey string) *Client {
	return &Client{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		apiKey:  strings.TrimSpace(apiKey),
		http:    &http.Client{Timeout: 20 * time.Second},
	}
}

func (c *Client) Configured() bool {
	return c != nil && (c.credentials != nil || (c.baseURL != "" && c.apiKey != ""))
}

type APIError struct {
	Status int
	Title  string
	Detail string
}

func (e *APIError) Error() string {
	if e.Detail != "" {
		return fmt.Sprintf("silo API %d: %s", e.Status, e.Detail)
	}
	if e.Title != "" {
		return fmt.Sprintf("silo API %d: %s", e.Status, e.Title)
	}
	return fmt.Sprintf("silo API error %d", e.Status)
}

func IsStatus(err error, status int) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.Status == status
}

func (c *Client) do(ctx context.Context, method, path string, body any, ifMatch string, actorUserID int, out any) (string, error) {
	if !c.Configured() {
		return "", fmt.Errorf("silo-bins plugin is not configured (missing silo_base_url or api_key)")
	}
	credential, err := c.credential(ctx)
	if err != nil {
		return "", err
	}
	var reqBody io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return "", err
		}
		reqBody = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, credential.BaseURL+path, reqBody)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+credential.Token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if ifMatch != "" {
		req.Header.Set("If-Match", ifMatch)
	}
	if actorUserID > 0 {
		req.Header.Set(HeaderActingOnBehalfOf, strconv.Itoa(actorUserID))
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode >= 400 {
		var problem struct {
			Title  string `json:"title"`
			Detail string `json:"detail"`
			Errors []struct {
				Location string `json:"location"`
				Detail   string `json:"detail"`
			} `json:"errors"`
		}
		_ = json.Unmarshal(raw, &problem)
		detail := problem.Detail
		if len(problem.Errors) > 0 && problem.Errors[0].Detail != "" {
			if detail != "" {
				detail += " (" + problem.Errors[0].Detail + ")"
			} else {
				detail = problem.Errors[0].Detail
			}
		}
		return "", &APIError{Status: resp.StatusCode, Title: problem.Title, Detail: detail}
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return "", fmt.Errorf("decode %s %s: %w", method, path, err)
		}
	}
	return resp.Header.Get("ETag"), nil
}

func newUUIDv4() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// --- Access Groups ---

type AccessGroup struct {
	ID                         string   `json:"id"`
	ParentGroupID              *string  `json:"parent_group_id"`
	Name                       string   `json:"name"`
	Description                string   `json:"description"`
	LibraryIDs                 []string `json:"library_ids"`
	MaxPlaybackQuality         string   `json:"max_playback_quality"`
	DownloadAllowed            bool     `json:"download_allowed"`
	DownloadTranscodeAllowed   bool     `json:"download_transcode_allowed"`
	TranscodeAllowed           bool     `json:"transcode_allowed"`
	AudioTranscodeAllowed      bool     `json:"audio_transcode_allowed"`
	MaxStreams                 int      `json:"max_streams"`
	MaxTranscodes              int      `json:"max_transcodes"`
	GroupMaxStreams            int      `json:"group_max_streams"`
	GroupMaxTranscodes         int      `json:"group_max_transcodes"`
	StreamPriority             int      `json:"stream_priority"`
	GroupEvictionPolicy        string   `json:"group_eviction_policy"`
	GroupEvictPausedFirst      bool     `json:"group_evict_paused_first"`
	MaxRemoteStreamBitrateKbps int      `json:"max_remote_stream_bitrate_kbps"`
	MaxLocalStreamBitrateKbps  int      `json:"max_local_stream_bitrate_kbps"`
	MaxProfiles                int      `json:"max_profiles"`
	AllowedPermissions         []string `json:"allowed_permissions"`
	RequestsAllowed            bool     `json:"requests_allowed"`
	IsDefault                  bool     `json:"is_default"`
	MemberCount                int      `json:"member_count,omitempty"`
}

func (g AccessGroup) NumericID() int64 {
	n, _ := strconv.ParseInt(g.ID, 10, 64)
	return n
}

func (g AccessGroup) NumericParentID() int64 {
	if g.ParentGroupID == nil {
		return 0
	}
	n, _ := strconv.ParseInt(*g.ParentGroupID, 10, 64)
	return n
}

func (c *Client) ListAccessGroups(ctx context.Context) ([]AccessGroup, error) {
	var all []AccessGroup
	cursor := ""
	seen := make(map[string]bool)
	for pageNum := 0; pageNum < defaultMaxPages; pageNum++ {
		path := "/api/v2/admin/access-groups?limit=200"
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		var page struct {
			Items []AccessGroup `json:"items"`
			Page  pageMeta      `json:"page"`
		}
		if _, err := c.do(ctx, http.MethodGet, path, nil, "", 0, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Items...)
		next, done, pErr := advancePagination("access-groups", pageNum, defaultMaxPages, cursor, seen, page.Page)
		if pErr != nil {
			return all, pErr
		}
		if done {
			break
		}
		cursor = next
	}
	return all, nil
}

func (c *Client) GetAccessGroup(ctx context.Context, id int64) (AccessGroup, string, error) {
	var g AccessGroup
	etag, err := c.do(ctx, http.MethodGet, fmt.Sprintf("/api/v2/admin/access-groups/%d", id), nil, "", 0, &g)
	return g, etag, err
}

func (c *Client) CreateAccessGroup(ctx context.Context, body map[string]any, actorUserID int) (AccessGroup, error) {
	var g AccessGroup
	_, err := c.do(ctx, http.MethodPost, "/api/v2/admin/access-groups", body, "", actorUserID, &g)
	return g, err
}

func (c *Client) UpdateAccessGroup(ctx context.Context, id int64, etag string, body map[string]any, actorUserID int) (AccessGroup, error) {
	var g AccessGroup
	_, err := c.do(ctx, http.MethodPut, fmt.Sprintf("/api/v2/admin/access-groups/%d", id), body, etag, actorUserID, &g)
	return g, err
}

func (c *Client) DeleteAccessGroup(ctx context.Context, id int64, etag string, actorUserID int) error {
	_, err := c.do(ctx, http.MethodDelete, fmt.Sprintf("/api/v2/admin/access-groups/%d", id), nil, etag, actorUserID, nil)
	return err
}

// --- Users & Profiles ---

type EffectivePolicy struct {
	LibraryIDs                 []string `json:"library_ids"`
	MaxPlaybackQuality         string   `json:"max_playback_quality"`
	MaxStreams                 int      `json:"max_streams"`
	MaxTranscodes              int      `json:"max_transcodes"`
	StreamPriority             int      `json:"stream_priority"`
	MaxRemoteStreamBitrateKbps int      `json:"max_remote_stream_bitrate_kbps"`
	MaxLocalStreamBitrateKbps  int      `json:"max_local_stream_bitrate_kbps"`
	MaxProfiles                int      `json:"max_profiles"`
	TranscodeAllowed           bool     `json:"transcode_allowed"`
	AudioTranscodeAllowed      bool     `json:"audio_transcode_allowed"`
	DownloadAllowed            bool     `json:"download_allowed"`
	DownloadTranscodeAllowed   bool     `json:"download_transcode_allowed"`
	RequestsAllowed            bool     `json:"requests_allowed"`
}

type AdminUser struct {
	ID                       string          `json:"id"`
	Username                 string          `json:"username"`
	Email                    string          `json:"email"`
	Role                     string          `json:"role"`
	Enabled                  bool            `json:"enabled"`
	IsOwner                  bool            `json:"is_owner"`
	AccessGroupID            *string         `json:"access_group_id"`
	LibraryIDs               []string        `json:"library_ids"`
	MaxPlaybackQuality       *string         `json:"max_playback_quality"`
	MaxStreams               *int            `json:"max_streams"`
	MaxTranscodes            *int            `json:"max_transcodes"`
	StreamPriority           *int            `json:"stream_priority"`
	MaxProfiles              *int            `json:"max_profiles"`
	TranscodeAllowed         *bool           `json:"transcode_allowed"`
	AudioTranscodeAllowed    *bool           `json:"audio_transcode_allowed"`
	DownloadAllowed          *bool           `json:"download_allowed"`
	DownloadTranscodeAllowed *bool           `json:"download_transcode_allowed"`
	RequestsAllowed          *bool           `json:"requests_allowed"`
	EffectivePolicy          EffectivePolicy `json:"effective_policy"`
	CreatedAt                string          `json:"created_at"`
	LastActiveAt             *string         `json:"last_active_at"`
}

func (u AdminUser) NumericID() int {
	n, _ := strconv.Atoi(u.ID)
	return n
}

func (u AdminUser) NumericGroupID() int64 {
	if u.AccessGroupID == nil {
		return 0
	}
	n, _ := strconv.ParseInt(*u.AccessGroupID, 10, 64)
	return n
}

type UserProfile struct {
	ID               string  `json:"id"`
	Name             string  `json:"name"`
	HasPIN           bool    `json:"has_pin"`
	IsPrimary        bool    `json:"is_primary"`
	IsChild          bool    `json:"is_child"`
	MaxContentRating *string `json:"max_content_rating,omitempty"`
	MaxAdvisoryAge   *int    `json:"max_advisory_age,omitempty"`
}

func (c *Client) ListUsers(ctx context.Context) ([]AdminUser, error) {
	var all []AdminUser
	cursor := ""
	seen := make(map[string]bool)
	for pageNum := 0; pageNum < defaultMaxPages; pageNum++ {
		path := "/api/v2/admin/users?limit=200"
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		var page struct {
			Items []AdminUser `json:"items"`
			Page  pageMeta    `json:"page"`
		}
		if _, err := c.do(ctx, http.MethodGet, path, nil, "", 0, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Items...)
		next, done, pErr := advancePagination("users", pageNum, defaultMaxPages, cursor, seen, page.Page)
		if pErr != nil {
			return all, pErr
		}
		if done {
			break
		}
		cursor = next
	}
	return all, nil
}

func (c *Client) GetUser(ctx context.Context, userID int) (AdminUser, string, error) {
	var u AdminUser
	etag, err := c.do(ctx, http.MethodGet, fmt.Sprintf("/api/v2/admin/users/%d", userID), nil, "", 0, &u)
	return u, etag, err
}

func (c *Client) CreateUser(ctx context.Context, body map[string]any, actorUserID int) (int, error) {
	var created struct {
		ID string `json:"id"`
	}
	if _, err := c.do(ctx, http.MethodPost, "/api/v2/admin/users", body, "", actorUserID, &created); err != nil {
		return 0, err
	}
	id, _ := strconv.Atoi(created.ID)
	return id, nil
}

func (c *Client) UpdateUser(ctx context.Context, userID int, etag string, body map[string]any, actorUserID int) error {
	_, err := c.do(ctx, http.MethodPut, fmt.Sprintf("/api/v2/admin/users/%d", userID), body, etag, actorUserID, nil)
	return err
}

func (c *Client) DeleteUser(ctx context.Context, userID int, etag string, actorUserID int) error {
	_, err := c.do(ctx, http.MethodDelete, fmt.Sprintf("/api/v2/admin/users/%d", userID), nil, etag, actorUserID, nil)
	return err
}

func (c *Client) ListUserProfiles(ctx context.Context, userID int) ([]UserProfile, error) {
	var resp struct {
		Items []UserProfile `json:"items"`
	}
	_, err := c.do(ctx, http.MethodGet, fmt.Sprintf("/api/v2/admin/users/%d/profiles", userID), nil, "", 0, &resp)
	return resp.Items, err
}

func (c *Client) CreateUserProfile(ctx context.Context, userID int, body map[string]any, actorUserID int) (UserProfile, error) {
	var p UserProfile
	_, err := c.do(ctx, http.MethodPost, fmt.Sprintf("/api/v2/admin/users/%d/profiles", userID), body, "", actorUserID, &p)
	return p, err
}

func (c *Client) UpdateUserProfile(ctx context.Context, userID int, profileID string, body map[string]any, actorUserID int) (UserProfile, error) {
	var p UserProfile
	_, err := c.do(ctx, http.MethodPatch, fmt.Sprintf("/api/v2/admin/users/%d/profiles/%s", userID, url.PathEscape(profileID)), body, "", actorUserID, &p)
	return p, err
}

func (c *Client) DeleteUserProfile(ctx context.Context, userID int, profileID string, actorUserID int) error {
	_, err := c.do(ctx, http.MethodDelete, fmt.Sprintf("/api/v2/admin/users/%d/profiles/%s", userID, url.PathEscape(profileID)), nil, "", actorUserID, nil)
	return err
}

type ProfileLibrary struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Type            string `json:"type"`
	SortOrder       int    `json:"sort_order"`
	HiddenByProfile bool   `json:"hidden_by_profile"`
}

func (c *Client) ListProfileLibraries(ctx context.Context, userID int, profileID string, includeHidden bool) ([]ProfileLibrary, error) {
	var resp struct {
		Items []ProfileLibrary `json:"items"`
	}
	path := fmt.Sprintf("/api/v2/admin/users/%d/profiles/%s/libraries", userID, url.PathEscape(profileID))
	if includeHidden {
		path += "?include_hidden=true"
	}
	_, err := c.do(ctx, http.MethodGet, path, nil, "", 0, &resp)
	return resp.Items, err
}

// ListProfileAllowedTitles returns the set of media/content item IDs currently
// explicitly allowed on the given profile. When the host Silo version does not
// implement GET .../allowed-titles (404/405/501), supported is false and err is nil.
func (c *Client) ListProfileAllowedTitles(ctx context.Context, userID int, profileID string) (map[string]bool, bool, error) {
	allowed := make(map[string]bool)
	cursor := ""
	seen := make(map[string]bool)
	basePath := fmt.Sprintf("/api/v2/admin/users/%d/profiles/%s/allowed-titles", userID, url.PathEscape(profileID))
	for pageNum := 0; pageNum < defaultMaxPages; pageNum++ {
		path := basePath + "?limit=200"
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		var raw json.RawMessage
		if _, err := c.do(ctx, http.MethodGet, path, nil, "", 0, &raw); err != nil {
			if pageNum == 0 && (IsStatus(err, http.StatusNotFound) || IsStatus(err, http.StatusMethodNotAllowed) || IsStatus(err, http.StatusNotImplemented)) {
				return nil, false, nil
			}
			return nil, false, err
		}
		var envelope struct {
			Items         []json.RawMessage `json:"items"`
			AllowedTitles []json.RawMessage `json:"allowed_titles"`
			TitleIDs      []json.RawMessage `json:"title_ids"`
			Page          pageMeta          `json:"page"`
		}
		if err := json.Unmarshal(raw, &envelope); err != nil {
			return nil, true, fmt.Errorf("decode profile allowed titles: %w", err)
		}
		rawItems := envelope.Items
		if len(rawItems) == 0 {
			rawItems = envelope.AllowedTitles
		}
		if len(rawItems) == 0 {
			rawItems = envelope.TitleIDs
		}
		for _, elem := range rawItems {
			var asStr string
			if err := json.Unmarshal(elem, &asStr); err == nil {
				if id := strings.TrimSpace(asStr); id != "" {
					allowed[id] = true
				}
				continue
			}
			var obj struct {
				ItemID      string `json:"item_id"`
				MediaItemID string `json:"media_item_id"`
				ContentID   string `json:"content_id"`
				TitleID     string `json:"title_id"`
				ID          string `json:"id"`
			}
			if err := json.Unmarshal(elem, &obj); err == nil {
				for _, cand := range []string{obj.ItemID, obj.MediaItemID, obj.ContentID, obj.TitleID, obj.ID} {
					if id := strings.TrimSpace(cand); id != "" {
						allowed[id] = true
						break
					}
				}
			}
		}
		next, done, pErr := advancePagination("profile-allowed-titles", pageNum, defaultMaxPages, cursor, seen, envelope.Page)
		if pErr != nil {
			return allowed, true, pErr
		}
		if done {
			break
		}
		cursor = next
	}
	return allowed, true, nil
}

func (c *Client) AllowProfileTitle(ctx context.Context, userID int, profileID, itemID string, actorUserID int) error {
	path := fmt.Sprintf("/api/v2/admin/users/%d/profiles/%s/allowed-titles/%s", userID, url.PathEscape(profileID), url.PathEscape(itemID))
	_, err := c.do(ctx, http.MethodPut, path, nil, "", actorUserID, nil)
	return err
}

func (c *Client) DisallowProfileTitle(ctx context.Context, userID int, profileID, itemID string, actorUserID int) error {
	path := fmt.Sprintf("/api/v2/admin/users/%d/profiles/%s/allowed-titles/%s", userID, url.PathEscape(profileID), url.PathEscape(itemID))
	_, err := c.do(ctx, http.MethodDelete, path, nil, "", actorUserID, nil)
	return err
}

// --- Profile-Scoped Catalog Browse (Library-Safe Collection Picker) ---

type CatalogItem struct {
	ContentID     string  `json:"content_id"`
	Title         string  `json:"title"`
	SeriesTitle   string  `json:"series_title,omitempty"`
	SeasonNumber  *int    `json:"season_number,omitempty"`
	EpisodeNumber *int    `json:"episode_number,omitempty"`
	Type          string  `json:"type"`
	Year          int     `json:"year,omitempty"`
	PosterURL     string  `json:"poster_url,omitempty"`
	ContentRating string  `json:"content_rating,omitempty"`
	AddedAt       *string `json:"added_at,omitempty"`
}

func (c *Client) SearchProfileCatalog(ctx context.Context, userID int, profileID, query string, limit int) ([]CatalogItem, error) {
	if limit <= 0 || limit > 40 {
		limit = 24
	}
	v := url.Values{}
	v.Set("limit", strconv.Itoa(limit))
	if strings.TrimSpace(query) != "" {
		v.Set("q", strings.TrimSpace(query))
	}
	var resp struct {
		Items []CatalogItem `json:"items"`
	}
	path := fmt.Sprintf("/api/v2/admin/users/%d/profiles/%s/catalog?%s", userID, url.PathEscape(profileID), v.Encode())
	_, err := c.do(ctx, http.MethodGet, path, nil, "", 0, &resp)
	return resp.Items, err
}

func (c *Client) ListProfileRecentlyAdded(ctx context.Context, userID int, profileID, mediaType string, limit int) ([]CatalogItem, error) {
	if limit <= 0 || limit > 40 {
		limit = 20
	}
	v := url.Values{}
	v.Set("sort", "-added_at")
	v.Set("limit", strconv.Itoa(limit))
	v.Set("skip_total", "true")
	if strings.TrimSpace(mediaType) != "" {
		v.Set("type", strings.TrimSpace(mediaType))
	}
	var resp struct {
		Items []CatalogItem `json:"items"`
	}
	path := fmt.Sprintf("/api/v2/admin/users/%d/profiles/%s/catalog?%s", userID, url.PathEscape(profileID), v.Encode())
	_, err := c.do(ctx, http.MethodGet, path, nil, "", 0, &resp)
	return resp.Items, err
}

// LookupProfileCatalogItem resolves authoritative catalog metadata for an exact
// content_id strictly within the given profile's accessible libraries.
// titleHint may accelerate search on large catalogs, but every returned field
// is sourced exclusively from Silo's response for an exact content_id match.
func (c *Client) LookupProfileCatalogItem(ctx context.Context, userID int, profileID, contentID, titleHint string) (CatalogItem, bool, error) {
	wantID := strings.TrimSpace(contentID)
	pid := strings.TrimSpace(profileID)
	if userID <= 0 || pid == "" || wantID == "" {
		return CatalogItem{}, false, nil
	}

	// 1. Prefer direct profile-scoped item lookup when supported by the host Silo version.
	var direct CatalogItem
	directPath := fmt.Sprintf("/api/v2/admin/users/%d/profiles/%s/catalog/%s", userID, url.PathEscape(pid), url.PathEscape(wantID))
	if _, err := c.do(ctx, http.MethodGet, directPath, nil, "", 0, &direct); err == nil {
		if strings.TrimSpace(direct.ContentID) == wantID {
			return direct, true, nil
		}
	} else if !IsStatus(err, http.StatusNotFound) && !IsStatus(err, http.StatusMethodNotAllowed) && !IsStatus(err, http.StatusNotImplemented) {
		return CatalogItem{}, false, err
	}

	// 2. Fast-path query with optional titleHint (strictly verifying exact ContentID match).
	if hint := strings.TrimSpace(titleHint); hint != "" {
		items, err := c.SearchProfileCatalog(ctx, userID, pid, hint, 40)
		if err != nil {
			return CatalogItem{}, false, err
		}
		for _, it := range items {
			if strings.TrimSpace(it.ContentID) == wantID {
				return it, true, nil
			}
		}
	}

	// 3. Authoritative paginated catalog scan (defeats forged title hints and catches out-of-Bin IDs).
	scanCatalog := func(mediaType string) (CatalogItem, bool, error) {
		cursor := ""
		seen := make(map[string]bool)
		for pageNum := 0; pageNum < defaultMaxPages; pageNum++ {
			v := url.Values{}
			v.Set("limit", "200")
			v.Set("skip_total", "true")
			if mediaType != "" {
				v.Set("type", mediaType)
			}
			if cursor != "" {
				v.Set("cursor", cursor)
			}
			var resp struct {
				Items []CatalogItem `json:"items"`
				Page  pageMeta      `json:"page"`
			}
			path := fmt.Sprintf("/api/v2/admin/users/%d/profiles/%s/catalog?%s", userID, url.PathEscape(pid), v.Encode())
			if _, err := c.do(ctx, http.MethodGet, path, nil, "", 0, &resp); err != nil {
				return CatalogItem{}, false, err
			}
			for _, it := range resp.Items {
				if strings.TrimSpace(it.ContentID) == wantID {
					return it, true, nil
				}
			}
			next, done, pErr := advancePagination("profile-catalog", pageNum, defaultMaxPages, cursor, seen, resp.Page)
			if pErr != nil {
				return CatalogItem{}, false, pErr
			}
			if done {
				break
			}
			cursor = next
		}
		return CatalogItem{}, false, nil
	}

	if item, ok, err := scanCatalog(""); err != nil || ok {
		return item, ok, err
	}
	return scanCatalog("episode")
}

// --- Personal Collections (Cross-Account Mirroring) ---

type PersonalCollection struct {
	ID               string `json:"id"`
	ProfileID        string `json:"profile_id,omitempty"`
	CreatorProfileID string `json:"creator_profile_id,omitempty"`
	Name             string `json:"name"`
	Description      string `json:"description"`
	CollectionType   string `json:"collection_type"`
	IsShared         bool   `json:"is_shared"`
	ItemCount        int    `json:"item_count"`
}

type BatchAddResult struct {
	Added          []string `json:"added"`
	AlreadyPresent []string `json:"already_present"`
	Skipped        []struct {
		ItemID string `json:"item_id"`
		Reason string `json:"reason"`
	} `json:"skipped"`
}

func (c *Client) ListProfileCollections(ctx context.Context, userID int, profileID string) ([]PersonalCollection, error) {
	var all []PersonalCollection
	cursor := ""
	seen := make(map[string]bool)
	basePath := fmt.Sprintf("/api/v2/admin/users/%d/profiles/%s/collections", userID, url.PathEscape(profileID))
	for pageNum := 0; pageNum < defaultMaxPages; pageNum++ {
		path := basePath
		if cursor != "" {
			path += "?limit=200&cursor=" + url.QueryEscape(cursor)
		}
		var resp struct {
			Items []PersonalCollection `json:"items"`
			Page  pageMeta             `json:"page"`
		}
		if _, err := c.do(ctx, http.MethodGet, path, nil, "", 0, &resp); err != nil {
			return nil, err
		}
		all = append(all, resp.Items...)
		next, done, pErr := advancePagination("profile-collections", pageNum, defaultMaxPages, cursor, seen, resp.Page)
		if pErr != nil {
			return all, pErr
		}
		if done {
			break
		}
		cursor = next
	}
	return all, nil
}

func (c *Client) CreateProfileCollection(ctx context.Context, userID int, profileID, name, description string, actorUserID int) (PersonalCollection, error) {
	var col PersonalCollection
	body := map[string]any{
		"name":            name,
		"description":     description,
		"collection_type": "manual",
		"is_shared":       false,
	}
	path := fmt.Sprintf("/api/v2/admin/users/%d/profiles/%s/collections", userID, url.PathEscape(profileID))
	_, err := c.do(ctx, http.MethodPost, path, body, "", actorUserID, &col)
	return col, err
}

func (c *Client) UpdateProfileCollection(ctx context.Context, userID int, profileID, collectionID, name, description string, actorUserID int) error {
	path := fmt.Sprintf("/api/v2/admin/users/%d/profiles/%s/collections/%s", userID, url.PathEscape(profileID), url.PathEscape(collectionID))
	_, etag, err := c.getProfileCollection(ctx, path)
	if err != nil {
		return err
	}
	body := map[string]any{
		"name":        name,
		"description": description,
		"is_shared":   false,
	}
	_, err = c.do(ctx, http.MethodPatch, path, body, etag, actorUserID, nil)
	return err
}

func (c *Client) GetProfileCollection(ctx context.Context, userID int, profileID, collectionID string) (PersonalCollection, string, error) {
	path := fmt.Sprintf("/api/v2/admin/users/%d/profiles/%s/collections/%s", userID, url.PathEscape(profileID), url.PathEscape(collectionID))
	return c.getProfileCollection(ctx, path)
}

func (c *Client) getProfileCollection(ctx context.Context, path string) (PersonalCollection, string, error) {
	var col PersonalCollection
	etag, err := c.do(ctx, http.MethodGet, path, nil, "", 0, &col)
	return col, etag, err
}

type ProfileCollectionItem struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

func (c *Client) ListProfileCollectionItemsWithTitles(ctx context.Context, userID int, profileID, collectionID string) ([]ProfileCollectionItem, error) {
	var all []ProfileCollectionItem
	cursor := ""
	seen := make(map[string]bool)
	for pageNum := 0; pageNum < defaultMaxPages; pageNum++ {
		path := fmt.Sprintf("/api/v2/admin/users/%d/profiles/%s/collections/%s/items?limit=200", userID, url.PathEscape(profileID), url.PathEscape(collectionID))
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		var resp struct {
			Items []struct {
				MediaItemID string `json:"media_item_id"`
				ContentID   string `json:"content_id"`
				Title       string `json:"title"`
			} `json:"items"`
			Page pageMeta `json:"page"`
		}
		if _, err := c.do(ctx, http.MethodGet, path, nil, "", 0, &resp); err != nil {
			return nil, err
		}
		for _, it := range resp.Items {
			id := strings.TrimSpace(it.MediaItemID)
			if id == "" {
				id = strings.TrimSpace(it.ContentID)
			}
			if id != "" {
				all = append(all, ProfileCollectionItem{
					ID:    id,
					Title: strings.TrimSpace(it.Title),
				})
			}
		}
		next, done, pErr := advancePagination("profile-collection-items", pageNum, defaultMaxPages, cursor, seen, resp.Page)
		if pErr != nil {
			return all, pErr
		}
		if done {
			break
		}
		cursor = next
	}
	return all, nil
}

func (c *Client) ListProfileCollectionItems(ctx context.Context, userID int, profileID, collectionID string) ([]string, error) {
	items, err := c.ListProfileCollectionItemsWithTitles(ctx, userID, profileID, collectionID)
	if err != nil {
		return nil, err
	}
	all := make([]string, 0, len(items))
	for _, it := range items {
		all = append(all, it.ID)
	}
	return all, nil
}

func (c *Client) AddProfileCollectionItemsBatch(ctx context.Context, userID int, profileID, collectionID string, itemIDs []string, actorUserID int) (BatchAddResult, error) {
	if len(itemIDs) == 0 {
		return BatchAddResult{}, nil
	}
	var resp BatchAddResult
	path := fmt.Sprintf("/api/v2/admin/users/%d/profiles/%s/collections/%s/items/batch", userID, url.PathEscape(profileID), url.PathEscape(collectionID))
	_, err := c.do(ctx, http.MethodPut, path, map[string]any{"item_ids": itemIDs}, "", actorUserID, &resp)
	return resp, err
}

func (c *Client) RemoveProfileCollectionItem(ctx context.Context, userID int, profileID, collectionID, itemID string, actorUserID int) error {
	path := fmt.Sprintf("/api/v2/admin/users/%d/profiles/%s/collections/%s/items/%s", userID, url.PathEscape(profileID), url.PathEscape(collectionID), url.PathEscape(itemID))
	_, err := c.do(ctx, http.MethodDelete, path, nil, "", actorUserID, nil)
	return err
}

func (c *Client) DeleteProfileCollection(ctx context.Context, userID int, profileID, collectionID string, actorUserID int) error {
	path := fmt.Sprintf("/api/v2/admin/users/%d/profiles/%s/collections/%s", userID, url.PathEscape(profileID), url.PathEscape(collectionID))
	_, etag, err := c.getProfileCollection(ctx, path)
	if err != nil {
		return err
	}
	_, err = c.do(ctx, http.MethodDelete, path, nil, etag, actorUserID, nil)
	return err
}

// --- Profile Home Sections ---

type ProfileSectionSetting struct {
	ID               string `json:"id"`
	Title            string `json:"title"`
	DefaultTitle     string `json:"default_title"`
	SectionType      string `json:"section_type"`
	Position         int    `json:"position"`
	Hidden           bool   `json:"hidden"`
	IsCustom         bool   `json:"is_custom"`
	VisibleToProfile bool   `json:"visible_to_profile"`
}

func (c *Client) GetProfileSectionSettings(ctx context.Context, userID int, profileID string) ([]ProfileSectionSetting, error) {
	var resp struct {
		Items []ProfileSectionSetting `json:"items"`
	}
	path := fmt.Sprintf("/api/v2/admin/users/%d/profiles/%s/sections/settings?scope=home", userID, url.PathEscape(profileID))
	_, err := c.do(ctx, http.MethodGet, path, nil, "", 0, &resp)
	return resp.Items, err
}

func (c *Client) ReplaceProfileSectionOverrides(ctx context.Context, userID int, profileID string, overrides []map[string]any, listedIDs []string, actorUserID int) error {
	path := fmt.Sprintf("/api/v2/admin/users/%d/profiles/%s/sections?scope=home", userID, url.PathEscape(profileID))
	body := map[string]any{
		"overrides": overrides,
	}
	if len(listedIDs) > 0 {
		body["listed_ids"] = listedIDs
	}
	_, err := c.do(ctx, http.MethodPut, path, body, "", actorUserID, nil)
	return err
}

// --- Invitations & Invite Codes ---

type Invitation struct {
	ID            string  `json:"id"`
	Email         string  `json:"email"`
	Delivery      string  `json:"delivery"`
	Role          string  `json:"role"`
	AccessGroupID *string `json:"access_group_id"`
	Status        string  `json:"status"`
	Note          string  `json:"note"`
	ExpiresAt     string  `json:"expires_at"`
}

func (i Invitation) NumericGroupID() int64 {
	if i.AccessGroupID == nil {
		return 0
	}
	n, _ := strconv.ParseInt(*i.AccessGroupID, 10, 64)
	return n
}

type InvitationDelivery struct {
	Invitation     Invitation `json:"invitation"`
	ClaimURL       string     `json:"claim_url"`
	DeliveryStatus string     `json:"delivery_status"`
}

func (c *Client) ListInvitations(ctx context.Context) ([]Invitation, error) {
	var all []Invitation
	cursor := ""
	seen := make(map[string]bool)
	for pageNum := 0; pageNum < defaultMaxPages; pageNum++ {
		path := "/api/v2/admin/invitations?limit=200"
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		var resp struct {
			Items []Invitation `json:"items"`
			Page  pageMeta     `json:"page"`
		}
		if _, err := c.do(ctx, http.MethodGet, path, nil, "", 0, &resp); err != nil {
			return nil, err
		}
		all = append(all, resp.Items...)
		next, done, pErr := advancePagination("invitations", pageNum, defaultMaxPages, cursor, seen, resp.Page)
		if pErr != nil {
			return all, pErr
		}
		if done {
			break
		}
		cursor = next
	}
	return all, nil
}

func (c *Client) CreateInvitation(ctx context.Context, body map[string]any, actorUserID int) (InvitationDelivery, error) {
	var out InvitationDelivery
	_, err := c.do(ctx, http.MethodPost, "/api/v2/admin/invitations", body, "", actorUserID, &out)
	return out, err
}

func (c *Client) RevokeInvitation(ctx context.Context, id string, actorUserID int) error {
	_, err := c.do(ctx, http.MethodDelete, "/api/v2/admin/invitations/"+url.PathEscape(id), nil, "", actorUserID, nil)
	return err
}

type InviteCode struct {
	ID            string  `json:"id"`
	Code          string  `json:"code"`
	Label         string  `json:"label"`
	Note          string  `json:"note,omitempty"`
	AccessGroupID *string `json:"access_group_id,omitempty"`
	MaxUses       int     `json:"max_uses"`
	UseCount      int     `json:"use_count"`
	Enabled       bool    `json:"enabled"`
}

func (c InviteCode) NumericGroupID() int64 {
	if c.AccessGroupID == nil {
		return 0
	}
	n, _ := strconv.ParseInt(*c.AccessGroupID, 10, 64)
	return n
}

func (c *Client) ListInviteCodes(ctx context.Context) ([]InviteCode, error) {
	var all []InviteCode
	cursor := ""
	seen := make(map[string]bool)
	for pageNum := 0; pageNum < defaultMaxPages; pageNum++ {
		path := "/api/v2/admin/invite-codes?limit=200"
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		var resp struct {
			Items []InviteCode `json:"items"`
			Page  pageMeta     `json:"page"`
		}
		if _, err := c.do(ctx, http.MethodGet, path, nil, "", 0, &resp); err != nil {
			return nil, err
		}
		all = append(all, resp.Items...)
		next, done, pErr := advancePagination("invite-codes", pageNum, defaultMaxPages, cursor, seen, resp.Page)
		if pErr != nil {
			return all, pErr
		}
		if done {
			break
		}
		cursor = next
	}
	return all, nil
}

func (c *Client) CreateInviteCode(ctx context.Context, body map[string]any, actorUserID int) (InviteCode, error) {
	var out InviteCode
	_, err := c.do(ctx, http.MethodPost, "/api/v2/admin/invite-codes", body, "", actorUserID, &out)
	return out, err
}

func (c *Client) TopUpInviteCode(ctx context.Context, id string, additionalUses, actorUserID int) (InviteCode, error) {
	var out InviteCode
	_, err := c.do(ctx, http.MethodPost, "/api/v2/admin/invite-codes/"+url.PathEscape(id)+"/top-up", map[string]any{
		"additional_uses": additionalUses,
	}, "", actorUserID, &out)
	return out, err
}

func (c *Client) UpdateInviteCode(ctx context.Context, id string, body map[string]any, actorUserID int) error {
	_, err := c.do(ctx, http.MethodPut, "/api/v2/admin/invite-codes/"+url.PathEscape(id), body, "", actorUserID, nil)
	return err
}

func (c *Client) DeleteInviteCode(ctx context.Context, id string, actorUserID int) error {
	_, err := c.do(ctx, http.MethodDelete, "/api/v2/admin/invite-codes/"+url.PathEscape(id), nil, "", actorUserID, nil)
	return err
}

// --- Sessions & Playback Control ---

type PlaybackSession struct {
	SessionID             string   `json:"session_id"`
	UserID                string   `json:"user_id"`
	Username              string   `json:"username"`
	ProfileID             string   `json:"profile_id"`
	ProfileName           string   `json:"profile_name"`
	MediaItemID           string   `json:"media_item_id,omitempty"`
	MediaTitle            string   `json:"media_title"`
	MediaType             string   `json:"media_type"`
	SeriesTitle           string   `json:"series_title,omitempty"`
	SeasonNumber          *int     `json:"season_number,omitempty"`
	EpisodeNumber         *int     `json:"episode_number,omitempty"`
	PlayMethod            string   `json:"play_method"`
	EffectivePlayMethod   string   `json:"effective_play_method"`
	IsPaused              bool     `json:"is_paused"`
	PositionSeconds       float64  `json:"position_seconds"`
	FileDuration          float64  `json:"file_duration"`
	ClientName            string   `json:"client_name"`
	ClientIP              string   `json:"client_ip"`
	DeviceID              string   `json:"device_id"`
	DevicePlatform        string   `json:"device_platform"`
	StreamLocation        string   `json:"stream_location"`
	AdaptationReasons     []string `json:"adaptation_reasons"`
	TargetResolution      string   `json:"target_resolution"`
	TargetBitrateKbps     *int     `json:"target_bitrate_kbps"`
	SourceBitrateKbps     *int     `json:"source_bitrate_kbps,omitempty"`
	SourceVideoCodec      string   `json:"source_video_codec"`
	SourceVideoResolution string   `json:"source_video_resolution,omitempty"`
	VideoDecision         string   `json:"video_decision"`
	AudioDecision         string   `json:"audio_decision"`
	StartedAt             string   `json:"started_at"`
	Controllable          bool     `json:"controllable"`
}

func (s PlaybackSession) NumericUserID() int {
	n, _ := strconv.Atoi(s.UserID)
	return n
}

func (s PlaybackSession) IsTranscoding() bool {
	if strings.EqualFold(strings.TrimSpace(s.VideoDecision), "transcode") {
		return true
	}
	m := strings.ToLower(strings.TrimSpace(s.EffectivePlayMethod))
	if m == "" {
		m = strings.ToLower(strings.TrimSpace(s.PlayMethod))
	}
	return m == "transcode"
}

func (s PlaybackSession) DisplayTitle() string {
	if s.SeriesTitle != "" && s.MediaTitle != "" {
		return s.SeriesTitle + " — " + s.MediaTitle
	}
	if s.MediaTitle != "" {
		return s.MediaTitle
	}
	return s.SeriesTitle
}

// ListSessionsSummary queries only the lightweight /admin/sessions/summary
// endpoint covered by admin:sessions:summary:read (or admin:monitor:read)
// without touching /api/v2/admin/sessions.
func (c *Client) ListSessionsSummary(ctx context.Context) ([]PlaybackSession, error) {
	var summary struct {
		Count int `json:"count"`
		Items []struct {
			UserID      string `json:"user_id"`
			MediaTitle  string `json:"media_title"`
			MediaType   string `json:"media_type"`
			SeriesTitle string `json:"series_title"`
			IsPaused    bool   `json:"is_paused"`
		} `json:"items"`
	}
	if _, err := c.do(ctx, http.MethodGet, "/api/v2/admin/sessions/summary?limit=100", nil, "", 0, &summary); err != nil {
		return nil, err
	}
	out := make([]PlaybackSession, 0, len(summary.Items))
	for _, it := range summary.Items {
		out = append(out, PlaybackSession{
			UserID:      it.UserID,
			MediaTitle:  it.MediaTitle,
			MediaType:   it.MediaType,
			SeriesTitle: it.SeriesTitle,
			IsPaused:    it.IsPaused,
		})
	}
	return out, nil
}

// ListSessions tries the full admin sessions endpoint (admin:monitor:read)
// first so session_id, transcode state, and progress are available for stop/
// message actions, falling back cleanly to /admin/sessions/summary if the key
// only holds admin:sessions:summary:read.
func (c *Client) ListSessions(ctx context.Context) ([]PlaybackSession, bool, error) {
	var all []PlaybackSession
	cursor := ""
	seen := make(map[string]bool)
	for pageNum := 0; pageNum < defaultMaxPages; pageNum++ {
		path := "/api/v2/admin/sessions?limit=200"
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		var full struct {
			Items []PlaybackSession `json:"items"`
			Page  pageMeta          `json:"page"`
		}
		_, err := c.do(ctx, http.MethodGet, path, nil, "", 0, &full)
		if err != nil {
			if pageNum == 0 && IsStatus(err, http.StatusForbidden) {
				break
			}
			return nil, false, err
		}
		for i := range full.Items {
			full.Items[i].Controllable = full.Items[i].SessionID != ""
		}
		all = append(all, full.Items...)
		next, done, pErr := advancePagination("sessions", pageNum, defaultMaxPages, cursor, seen, full.Page)
		if pErr != nil {
			return all, true, pErr
		}
		if done {
			return all, true, nil
		}
		cursor = next
	}

	out, err2 := c.ListSessionsSummary(ctx)
	if err2 != nil {
		return nil, false, err2
	}
	return out, false, nil
}

func (c *Client) TerminateSession(ctx context.Context, sessionID, reason string, actorUserID int) error {
	body := map[string]any{}
	if strings.TrimSpace(reason) != "" {
		body["reason"] = strings.TrimSpace(reason)
	}
	_, err := c.do(ctx, http.MethodPost, "/api/v2/admin/sessions/"+url.PathEscape(sessionID)+"/terminate", body, "", actorUserID, nil)
	return err
}

func (c *Client) MessageSession(ctx context.Context, sessionID, text string, actorUserID int) error {
	return c.MessageSessionTitled(ctx, sessionID, "Bin Steward", text, actorUserID)
}

func (c *Client) MessageSessionTitled(ctx context.Context, sessionID, title, text string, actorUserID int) error {
	title = strings.TrimSpace(title)
	if title == "" {
		title = "Bin Steward"
	}
	_, err := c.do(ctx, http.MethodPost, "/api/v2/admin/sessions/"+url.PathEscape(sessionID)+"/message", map[string]any{
		"command_id": newUUIDv4(),
		"sequence":   time.Now().UnixMilli(),
		"title":      title,
		"message":    text,
	}, "", actorUserID, nil)
	return err
}

// --- Playback History ---

type PlaybackHistoryEntry struct {
	SessionID         string   `json:"session_id"`
	UserID            string   `json:"user_id"`
	Username          string   `json:"username"`
	ProfileID         string   `json:"profile_id"`
	ProfileName       string   `json:"profile_name"`
	MediaItemID       string   `json:"media_item_id"`
	MediaTitle        string   `json:"media_title"`
	SeriesTitle       string   `json:"series_title"`
	SeasonNumber      *int     `json:"season_number,omitempty"`
	EpisodeNumber     *int     `json:"episode_number,omitempty"`
	MediaType         string   `json:"media_type"`
	LibraryName       *string  `json:"library_name"`
	PlayMethod        string   `json:"play_method"`
	VideoDecision     *string  `json:"video_decision"`
	AudioDecision     *string  `json:"audio_decision"`
	AdaptationReasons []string `json:"adaptation_reasons"`
	TargetResolution  *string  `json:"target_resolution"`
	TargetBitrateKbps *int     `json:"target_bitrate_kbps"`
	TranscodeHWAccel  *string  `json:"transcode_hw_accel"`
	SourceVideoCodec  *string  `json:"source_video_codec"`
	SourceBitrateKbps *int     `json:"source_bitrate_kbps"`
	SourceResolution  *string  `json:"source_resolution"`
	Completed         bool     `json:"completed"`
	ClientName        *string  `json:"client_name"`
	ClientIP          *string  `json:"client_ip"`
	DeviceID          *string  `json:"device_id"`
	DevicePlatform    *string  `json:"device_platform"`
	StreamLocation    *string  `json:"stream_location"`
	StartedAt         string   `json:"started_at"`
	EndedAt           string   `json:"ended_at"`
	PlayedSeconds     *float64 `json:"played_seconds"`
	DurationSeconds   *float64 `json:"duration_seconds"`
	PausedSeconds     *float64 `json:"paused_seconds"`
	EndReason         *string  `json:"end_reason"`
}

func (e PlaybackHistoryEntry) NumericUserID() int {
	n, _ := strconv.Atoi(e.UserID)
	return n
}

func (e PlaybackHistoryEntry) DisplayTitle() string {
	st := strings.TrimSpace(e.SeriesTitle)
	mt := strings.TrimSpace(e.MediaTitle)
	if st != "" && mt != "" {
		return st + " — " + mt
	}
	if mt != "" {
		return mt
	}
	return st
}

func (e PlaybackHistoryEntry) NormalizedPlayMethod() string {
	if e.VideoDecision != nil {
		switch strings.ToLower(strings.TrimSpace(*e.VideoDecision)) {
		case "transcode":
			return "transcode"
		case "remux", "direct_stream":
			return "remux"
		}
	}
	switch strings.ToLower(strings.TrimSpace(e.PlayMethod)) {
	case "transcode":
		return "transcode"
	case "remux", "direct_stream":
		return "remux"
	default:
		return "direct"
	}
}

func (e PlaybackHistoryEntry) WatchedSeconds() float64 {
	if e.PlayedSeconds != nil && *e.PlayedSeconds > 0 {
		return *e.PlayedSeconds
	}
	start, err1 := parseHistoryTime(e.StartedAt)
	end, err2 := parseHistoryTime(e.EndedAt)
	if err1 != nil || err2 != nil {
		return 0
	}
	diff := end.Sub(start).Seconds()
	if diff < 0 {
		return 0
	}
	return diff
}

func parseHistoryTime(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, errors.New("empty timestamp")
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t, nil
	}
	return time.Parse(time.RFC3339, raw)
}

func (c *Client) ListPlaybackHistory(ctx context.Context, userID int, profileID string, endedAfter time.Time) ([]PlaybackHistoryEntry, error) {
	const maxPages = 10
	var all []PlaybackHistoryEntry
	cursor := ""
	seen := make(map[string]bool)
	for pageNum := 0; pageNum < maxPages; pageNum++ {
		v := url.Values{}
		v.Set("limit", "200")
		if !endedAfter.IsZero() {
			v.Set("ended_after", endedAfter.UTC().Format(time.RFC3339))
		}
		if userID > 0 {
			v.Set("user_id", strconv.Itoa(userID))
		}
		if pid := strings.TrimSpace(profileID); pid != "" {
			v.Set("profile_id", pid)
		}
		if cursor != "" {
			v.Set("cursor", cursor)
		}
		path := "/api/v2/admin/playback-history?" + v.Encode()
		var resp struct {
			Items []PlaybackHistoryEntry `json:"items"`
			Page  pageMeta               `json:"page"`
		}
		if _, err := c.do(ctx, http.MethodGet, path, nil, "", 0, &resp); err != nil {
			return nil, err
		}
		all = append(all, resp.Items...)
		next, done, pErr := advancePagination("playback-history", pageNum, maxPages, cursor, seen, resp.Page)
		if pErr != nil {
			return all, pErr
		}
		if done {
			break
		}
		cursor = next
	}
	return all, nil
}

// --- Member Login Sessions (Upstream #2568) ---

type LoginSession struct {
	ID             string  `json:"id"`
	DeviceName     string  `json:"device_name"`
	DevicePlatform string  `json:"device_platform,omitempty"`
	IPAddress      string  `json:"ip_address"`
	CreatedAt      string  `json:"created_at"`
	ExpiresAt      string  `json:"expires_at"`
	LastSeenAt     *string `json:"last_seen_at,omitempty"`
	Current        bool    `json:"current"`
}

func (c *Client) ListUserLoginSessions(ctx context.Context, userID int) ([]LoginSession, error) {
	const maxPages = 5
	var all []LoginSession
	cursor := ""
	seen := make(map[string]bool)
	for pageNum := 0; pageNum < maxPages; pageNum++ {
		path := fmt.Sprintf("/api/v2/admin/users/%d/login-sessions?limit=100", userID)
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		var resp struct {
			Items []LoginSession `json:"items"`
			Page  pageMeta       `json:"page"`
		}
		if _, err := c.do(ctx, http.MethodGet, path, nil, "", 0, &resp); err != nil {
			return nil, err
		}
		all = append(all, resp.Items...)
		next, done, pErr := advancePagination("login-sessions", pageNum, maxPages, cursor, seen, resp.Page)
		if pErr != nil {
			return all, pErr
		}
		if done {
			break
		}
		cursor = next
	}
	if all == nil {
		all = []LoginSession{}
	}
	return all, nil
}

func (c *Client) RevokeUserLoginSession(ctx context.Context, userID int, sessionID string, actorUserID int) error {
	path := fmt.Sprintf("/api/v2/admin/users/%d/login-sessions/%s", userID, url.PathEscape(sessionID))
	_, err := c.do(ctx, http.MethodDelete, path, nil, "", actorUserID, nil)
	return err
}

func (c *Client) RevokeAllUserLoginSessions(ctx context.Context, userID int, actorUserID int) (int, error) {
	var resp struct {
		Revoked int `json:"revoked"`
	}
	path := fmt.Sprintf("/api/v2/admin/users/%d/login-sessions", userID)
	_, err := c.do(ctx, http.MethodDelete, path, nil, "", actorUserID, &resp)
	return resp.Revoked, err
}

// --- Media Requests ---

type MediaRequest struct {
	ID                   string `json:"id"`
	RequestedByUserID    string `json:"requested_by_user_id"`
	RequestedByProfileID string `json:"requested_by_profile_id"`
	Title                string `json:"title"`
	MediaType            string `json:"media_type"`
	TMDBID               int    `json:"tmdb_id"`
	Year                 *int   `json:"year,omitempty"`
	Overview             string `json:"overview,omitempty"`
	IsAnime              bool   `json:"is_anime"`
	Seasons              []int  `json:"seasons,omitempty"`
	Source               string `json:"source,omitempty"`
	Status               string `json:"status"`
	Outcome              string `json:"outcome"`
	State                string `json:"state"`
	OutcomeReason        string `json:"outcome_reason,omitempty"`
	CreatedAt            string `json:"created_at"`
}

type RequestMediaCastMember struct {
	Name      string `json:"name"`
	Character string `json:"character,omitempty"`
	Order     int    `json:"order"`
}

type RequestMediaDetail struct {
	MediaType           string                   `json:"media_type"`
	TMDBID              int                      `json:"tmdb_id"`
	Title               string                   `json:"title"`
	OriginalTitle       string                   `json:"original_title,omitempty"`
	OriginalLanguage    string                   `json:"original_language,omitempty"`
	OriginCountries     []string                 `json:"origin_countries,omitempty"`
	Tagline             string                   `json:"tagline,omitempty"`
	Overview            string                   `json:"overview,omitempty"`
	ReleaseDate         string                   `json:"release_date,omitempty"`
	Year                int                      `json:"year,omitempty"`
	Runtime             int                      `json:"runtime,omitempty"`
	Genres              []string                 `json:"genres"`
	VoteAverage         float64                  `json:"vote_average,omitempty"`
	VoteCount           int                      `json:"vote_count,omitempty"`
	Status              string                   `json:"status,omitempty"`
	ContentRating       string                   `json:"content_rating,omitempty"`
	ProductionCompanies []string                 `json:"production_companies"`
	Networks            []string                 `json:"networks"`
	NumberOfSeasons     int                      `json:"number_of_seasons,omitempty"`
	NumberOfEpisodes    int                      `json:"number_of_episodes,omitempty"`
	Director            string                   `json:"director,omitempty"`
	Creators            []string                 `json:"creators"`
	Cast                []RequestMediaCastMember `json:"cast"`
}

func (c *Client) GetRequestMediaDetail(ctx context.Context, mediaType string, tmdbID int) (RequestMediaDetail, error) {
	if tmdbID <= 0 {
		return RequestMediaDetail{}, fmt.Errorf("invalid tmdb_id %d", tmdbID)
	}
	mt := strings.ToLower(strings.TrimSpace(mediaType))
	switch mt {
	case "movie":
	case "series", "tv", "show":
		mt = "series"
	default:
		return RequestMediaDetail{}, fmt.Errorf("unsupported request media_type %q", mediaType)
	}

	var detail RequestMediaDetail
	path := fmt.Sprintf("/api/v2/admin/requests/media-detail/%s/%d", url.PathEscape(mt), tmdbID)
	_, err := c.do(ctx, http.MethodGet, path, nil, "", 0, &detail)
	return detail, err
}

func (r MediaRequest) NumericUserID() int {
	n, _ := strconv.Atoi(r.RequestedByUserID)
	return n
}

func (c *Client) ListRequests(ctx context.Context) ([]MediaRequest, error) {
	const maxPages = 10
	var all []MediaRequest
	cursor := ""
	seen := make(map[string]bool)
	for pageNum := 0; pageNum < maxPages; pageNum++ {
		path := "/api/v2/admin/requests?limit=50"
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		var page struct {
			Items []MediaRequest `json:"items"`
			Page  pageMeta       `json:"page"`
		}
		if _, err := c.do(ctx, http.MethodGet, path, nil, "", 0, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Items...)
		next, done, pErr := advancePagination("requests", pageNum, maxPages, cursor, seen, page.Page)
		if pErr != nil {
			return all, pErr
		}
		if done {
			break
		}
		cursor = next
	}
	return all, nil
}

func (c *Client) ApproveRequest(ctx context.Context, id string, actorUserID int) error {
	_, err := c.do(ctx, http.MethodPost, "/api/v2/admin/requests/"+url.PathEscape(id)+"/approve", map[string]any{}, "", actorUserID, nil)
	return err
}

func (c *Client) DeclineRequest(ctx context.Context, id, reason string, actorUserID int) error {
	_, err := c.do(ctx, http.MethodPost, "/api/v2/admin/requests/"+url.PathEscape(id)+"/decline", map[string]any{"reason": reason}, "", actorUserID, nil)
	return err
}
