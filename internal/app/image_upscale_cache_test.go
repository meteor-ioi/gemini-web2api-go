package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func resetUpscaleTicketsForTest() {
	upscaleTicketMu.Lock()
	upscaleTickets = map[string]*upscaleTicket{}
	upscaleTicketMu.Unlock()
}

func makeUpscaleTestRaw() string {
	inner := fmt.Sprintf(`[[null,["c_upscale1","r_upscale1"],null,null,%s]]`, testImageBlock)
	return fmt.Sprintf(`[["wrb.fr",null,%q]]`, fmt.Sprintf(`[null,["c_upscale1","r_upscale1"],null,null,[[["rc_upscale1",["ok"]],%s]]]`, testImageBlock)) + "\n" + inner
}

func TestImageUpscaleStoreAndHandle(t *testing.T) {
	resetUpscaleTicketsForTest()
	defer resetUpscaleTicketsForTest()

	raw := makeUpscaleTestRaw()
	if got := storeUpscaleTicket(raw, "", "r_1", "rc_1", "c=1", "sap", "xsrf", "", "image/png", 0, 1, false); got != "" {
		t.Fatalf("expected empty id when cid missing, got %q", got)
	}

	id := storeUpscaleTicket(raw, "c_upscale1", "r_upscale1", "rc_upscale1", "SID=abc", "sap", "xsrf-tok", "", "image/jpeg", 0, 7, false)
	if id == "" {
		t.Fatal("expected non-empty upscale ticket id")
	}

	origFn := upscaleTicketFetchFn
	defer func() { upscaleTicketFetchFn = origFn }()

	calls := 0
	// Minimal JPEG header bytes so http.DetectContentType returns image/jpeg.
	fakeJpeg := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01}
	upscaleTicketFetchFn = func(tk *upscaleTicket) (string, []byte, error) {
		calls++
		if tk.CID != "c_upscale1" || tk.RID != "r_upscale1" || tk.RCID != "rc_upscale1" {
			t.Fatalf("unexpected ticket ids: %+v", tk)
		}
		return "image/jpeg", fakeJpeg, nil
	}

	req := httptest.NewRequest("GET", "/v1/images/upscale/"+id, nil)
	w := httptest.NewRecorder()
	handleImageUpscale(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); ct != "image/jpeg" {
		t.Fatalf("expected image/jpeg, got %q", ct)
	}
	if w.Body.Len() != len(fakeJpeg) {
		t.Fatalf("expected %d bytes, got %d", len(fakeJpeg), w.Body.Len())
	}

	// Second call should hit memory cache without calling upstream fetch again.
	req2 := httptest.NewRequest("POST", "/v1/images/upscale/"+id, nil)
	w2 := httptest.NewRecorder()
	handleImageUpscale(w2, req2)
	if w2.Code != http.StatusOK {
		t.Fatalf("expected 200 on cached hit, got %d", w2.Code)
	}
	if calls != 1 {
		t.Fatalf("expected upscaleTicketFetchFn called once, got %d", calls)
	}
}

func TestImageUpscaleExpiredAndInvalid(t *testing.T) {
	resetUpscaleTicketsForTest()
	defer resetUpscaleTicketsForTest()

	reqMissing := httptest.NewRequest("GET", "/v1/images/upscale/up_nonexistent", nil)
	wMissing := httptest.NewRecorder()
	handleImageUpscale(wMissing, reqMissing)
	if wMissing.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for nonexistent ticket, got %d", wMissing.Code)
	}

	raw := makeUpscaleTestRaw()
	id := storeUpscaleTicket(raw, "c_exp", "r_exp", "rc_exp", "SID=abc", "sap", "xsrf", "", "image/jpeg", 0, 1, false)
	if id == "" {
		t.Fatal("expected valid ticket id")
	}

	upscaleTicketMu.Lock()
	upscaleTickets[id].ExpiresAt = time.Now().Add(-time.Second)
	upscaleTicketMu.Unlock()

	reqExp := httptest.NewRequest("GET", "/v1/images/upscale/"+id, nil)
	wExp := httptest.NewRecorder()
	handleImageUpscale(wExp, reqExp)
	if wExp.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for expired ticket, got %d", wExp.Code)
	}
}
