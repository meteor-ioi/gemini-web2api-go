package app

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	upscaleTicketTTL             = 45 * time.Minute
	upscaleTicketMaxEntries      = 200
	upscaleCachedImageMaxEntries = 12
)

type upscaleTicket struct {
	ID          string
	Blocks      [][]interface{}
	CID         string
	RID         string
	RCID        string
	AccountID   int64
	Cookie      string
	SAPISID     string
	XSRF        string
	ProxyURL    string
	DefaultMime string
	AuthUser    int
	AutoDelete  bool
	CreatedAt   time.Time
	ExpiresAt   time.Time
	CachedMime  string
	CachedData  []byte
	CachedAt    time.Time
}

var (
	upscaleTicketMu      sync.Mutex
	upscaleTickets       = map[string]*upscaleTicket{}
	upscaleTicketFetchFn = fetchUpscaleFromTicket
)

func newUpscaleTicketID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err == nil {
		return "up_" + hex.EncodeToString(b[:])
	}
	return fmt.Sprintf("up_%d", time.Now().UnixNano())
}

// storeUpscaleTicket 在内存中短期缓存生图放大所需的会话凭证，返回可对外暴露的 ticket ID。
// 缺关键凭证或响应里没有图片信息块时返回空串。
func storeUpscaleTicket(raw, cid, rid, rcid, cookie, sapisid, xsrf, proxyURL, defaultMime string, authuser int, accountID int64, autoDelete bool) string {
	if cid == "" || rid == "" || cookie == "" || xsrf == "" {
		return ""
	}
	blocks := findImageGenBlocks(raw)
	if len(blocks) == 0 {
		return ""
	}
	if rcid == "" {
		_, _, parsedRCID, _ := parseConvIDs(raw)
		rcid = parsedRCID
		if rcid == "" {
			rcid = rcidInTurnRe.FindString(raw)
		}
	}
	if rcid == "" {
		return ""
	}

	now := time.Now()
	id := newUpscaleTicketID()
	t := &upscaleTicket{
		ID:          id,
		Blocks:      blocks,
		CID:         cid,
		RID:         rid,
		RCID:        rcid,
		AccountID:   accountID,
		Cookie:      cookie,
		SAPISID:     sapisid,
		XSRF:        xsrf,
		ProxyURL:    proxyURL,
		DefaultMime: defaultMime,
		AuthUser:    authuser,
		AutoDelete:  autoDelete,
		CreatedAt:   now,
		ExpiresAt:   now.Add(upscaleTicketTTL),
	}

	upscaleTicketMu.Lock()
	upscaleTickets[id] = t
	evicted := pruneUpscaleTicketsLocked(now)
	upscaleTicketMu.Unlock()

	cleanupEvictedUpscaleConversations(evicted)
	return id
}

func pruneUpscaleTicketsLocked(now time.Time) []*upscaleTicket {
	var evicted []*upscaleTicket
	for id, t := range upscaleTickets {
		if !t.ExpiresAt.After(now) {
			evicted = append(evicted, t)
			delete(upscaleTickets, id)
		}
	}
	for len(upscaleTickets) > upscaleTicketMaxEntries {
		var oldestID string
		var oldest *upscaleTicket
		for id, t := range upscaleTickets {
			if oldest == nil || t.CreatedAt.Before(oldest.CreatedAt) {
				oldest = t
				oldestID = id
			}
		}
		if oldestID == "" {
			break
		}
		evicted = append(evicted, oldest)
		delete(upscaleTickets, oldestID)
	}
	return evicted
}

func trimUpscaleImageCacheLocked() {
	count := 0
	for _, t := range upscaleTickets {
		if len(t.CachedData) > 0 {
			count++
		}
	}
	for count > upscaleCachedImageMaxEntries {
		var oldest *upscaleTicket
		for _, t := range upscaleTickets {
			if len(t.CachedData) == 0 {
				continue
			}
			if oldest == nil || t.CachedAt.Before(oldest.CachedAt) {
				oldest = t
			}
		}
		if oldest == nil {
			break
		}
		oldest.CachedMime = ""
		oldest.CachedData = nil
		oldest.CachedAt = time.Time{}
		count--
	}
}

func cleanupEvictedUpscaleConversations(evicted []*upscaleTicket) {
	for _, t := range evicted {
		if t != nil && t.AutoDelete && t.CID != "" && t.Cookie != "" && t.XSRF != "" {
			go deleteConversation(t.CID, t.Cookie, t.SAPISID, t.XSRF, t.ProxyURL, t.AuthUser)
		}
	}
}

func fetchUpscaleFromTicket(t *upscaleTicket) (string, []byte, error) {
	if t == nil || len(t.Blocks) == 0 {
		return "", nil, fmt.Errorf("缺少图片信息块")
	}
	params, err := buildUpscaleParams(t.Blocks[0], t.RID, t.RCID, t.CID)
	if err != nil {
		return "", nil, err
	}
	dl, err := requestUpscale(params, t.CID, t.Cookie, t.SAPISID, t.XSRF, t.ProxyURL, t.AuthUser)
	if err != nil {
		if newXSRF, xerr := getXSRF(t.Cookie, t.AuthUser, t.ProxyURL); xerr == nil && newXSRF != "" {
			t.XSRF = newXSRF
			dl, err = requestUpscale(params, t.CID, t.Cookie, t.SAPISID, t.XSRF, t.ProxyURL, t.AuthUser)
		}
		if err != nil {
			return "", nil, err
		}
	}
	mime, data, err := downloadUpscaled(upscaleDownloadURL(dl), t.Cookie, t.ProxyURL, t.DefaultMime, t.AuthUser)
	if err != nil {
		return "", nil, err
	}
	if sniff := http.DetectContentType(data); !strings.HasPrefix(sniff, "image/") {
		return "", nil, fmt.Errorf("放大图下载回来不是图片（%s，%d 字节）", sniff, len(data))
	} else if !strings.HasPrefix(mime, "image/") {
		mime = sniff
	}
	return mime, data, nil
}

func fetchUpscaleByTicketID(id string) (string, []byte, int, error) {
	now := time.Now()
	upscaleTicketMu.Lock()
	evicted := pruneUpscaleTicketsLocked(now)
	t, ok := upscaleTickets[id]
	if !ok || !t.ExpiresAt.After(now) {
		if ok {
			evicted = append(evicted, t)
			delete(upscaleTickets, id)
		}
		upscaleTicketMu.Unlock()
		cleanupEvictedUpscaleConversations(evicted)
		return "", nil, http.StatusNotFound, fmt.Errorf("upscale ticket not found or expired")
	}
	if len(t.CachedData) > 0 {
		mime := t.CachedMime
		data := append([]byte(nil), t.CachedData...)
		upscaleTicketMu.Unlock()
		cleanupEvictedUpscaleConversations(evicted)
		return mime, data, http.StatusOK, nil
	}
	snapshot := *t
	upscaleTicketMu.Unlock()
	cleanupEvictedUpscaleConversations(evicted)

	mime, data, err := upscaleTicketFetchFn(&snapshot)
	if err != nil {
		return "", nil, http.StatusBadGateway, err
	}

	upscaleTicketMu.Lock()
	if cur, exists := upscaleTickets[id]; exists {
		if snapshot.XSRF != "" && snapshot.XSRF != cur.XSRF {
			cur.XSRF = snapshot.XSRF
		}
		cur.CachedMime = mime
		cur.CachedData = append([]byte(nil), data...)
		cur.CachedAt = time.Now()
		trimUpscaleImageCacheLocked()
	}
	upscaleTicketMu.Unlock()

	return mime, data, http.StatusOK, nil
}

func handleImageUpscale(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case "OPTIONS":
		handleOptions(w, r)
		return
	case "GET", "POST":
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]interface{}{
			"error": map[string]string{"message": "method not allowed"},
		})
		return
	}

	id := strings.Trim(strings.TrimPrefix(r.URL.Path, "/v1/images/upscale/"), "/")
	if id == "" || strings.Contains(id, "/") {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{
			"error": map[string]string{"message": "missing upscale id", "code": "invalid_request_error"},
		})
		return
	}

	mime, data, status, err := fetchUpscaleByTicketID(id)
	if err != nil {
		code := "upscale_failed"
		if status == http.StatusNotFound {
			code = "upscale_ticket_expired"
		}
		writeJSON(w, status, map[string]interface{}{
			"error": map[string]string{"message": err.Error(), "code": code},
		})
		return
	}

	if mime == "" {
		mime = "image/jpeg"
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
