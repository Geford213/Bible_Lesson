package lessonsclient

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestLessonsClientDoesNotFollowRedirects(t *testing.T) {
	var targetRequests atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		targetRequests.Add(1)
	}))
	defer target.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/collect", http.StatusFound)
	}))
	defer redirect.Close()

	client := New(redirect.URL, "service-secret")
	response, err := client.http.Get(redirect.URL + "/internal")
	if err != nil {
		t.Fatalf("Lessons client request: %v", err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusFound {
		t.Fatalf("status = %d, want 302 without following redirect", response.StatusCode)
	}
	if targetRequests.Load() != 0 {
		t.Fatalf("redirect target received %d request(s), want none", targetRequests.Load())
	}
}
