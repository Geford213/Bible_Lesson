package clients

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestInternalClientsDoNotFollowRedirects(t *testing.T) {
	var targetRequests atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		targetRequests.Add(1)
	}))
	defer target.Close()

	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/collect", http.StatusFound)
	}))
	defer redirect.Close()

	provided := redirect.Client()
	auth, user, err := New(Config{
		AuthBaseURL: redirect.URL, UserBaseURL: redirect.URL,
		AuthServiceToken: "auth-service-secret-for-tests-32-bytes-minimum",
		UserServiceToken: "user-service-secret-for-tests-32-bytes-minimum", HTTPClient: provided,
	})
	if err != nil {
		t.Fatal(err)
	}
	notification, err := NewNotificationClient(redirect.URL, "service-secret-for-tests-32-bytes-minimum", provided)
	if err != nil {
		t.Fatal(err)
	}
	for name, client := range map[string]*http.Client{
		"Auth": auth.http, "User": user.http, "Notification": notification.http,
	} {
		response, err := client.Get(redirect.URL + "/internal")
		if err != nil {
			t.Fatalf("%s client request: %v", name, err)
		}
		_ = response.Body.Close()
		if response.StatusCode != http.StatusFound {
			t.Errorf("%s client followed redirect: status=%d", name, response.StatusCode)
		}
	}
	if targetRequests.Load() != 0 {
		t.Fatalf("redirect target received %d request(s), want none", targetRequests.Load())
	}
	if provided.CheckRedirect != nil {
		t.Fatal("New mutated the caller-owned HTTP client's redirect policy")
	}
}
