package siloclient

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestHostCredentialRotationAndRevocationPreserveActor(t *testing.T) {
	var tokens, actors []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tokens = append(tokens, r.Header.Get("Authorization"))
		actors = append(actors, r.Header.Get(HeaderActingOnBehalfOf))
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	revoked := errors.New("revoked")
	token := "first"
	client := NewWithCredentials(func(context.Context) (Credential, error) {
		if token == "" {
			return Credential{}, revoked
		}
		return Credential{BaseURL: server.URL, Token: token, Scopes: []string{ScopeAdminUsers}, HostManaged: true}, nil
	})
	for _, next := range []string{"first", "second"} {
		token = next
		if _, err := client.do(context.Background(), http.MethodPost, "/operation", nil, "", 42, nil); err != nil {
			t.Fatal(err)
		}
	}
	token = ""
	if _, err := client.do(context.Background(), http.MethodPost, "/operation", nil, "", 42, nil); !errors.Is(err, revoked) {
		t.Fatalf("revoked mutation: %v", err)
	}
	if !reflect.DeepEqual(tokens, []string{"Bearer first", "Bearer second"}) || !reflect.DeepEqual(actors, []string{"42", "42"}) {
		t.Fatalf("requests tokens=%v actors=%v", tokens, actors)
	}
}

func TestHostGrantsAvoidHTTPProbesAndReflectRevocation(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; w.WriteHeader(500) }))
	defer server.Close()
	denied := errors.New("denied")
	grants := []string{ScopeAdminUsers, ScopeAdminAccessGroupsRead}
	client := NewWithCredentials(func(context.Context) (Credential, error) {
		if grants == nil {
			return Credential{}, denied
		}
		return Credential{BaseURL: server.URL, Token: "current", Scopes: grants, HostManaged: true}, nil
	})
	result, err := client.ProbeGrantedScopes(context.Background())
	if err != nil || !result.Scopes[ScopeAdminUsers] || !result.AccessGroupsRead || result.Scopes[ScopeAdminSessionsControl] || result.Source != "host_grants" {
		t.Fatalf("grants=%+v err=%v", result, err)
	}
	grants = nil
	if _, err := client.ProbeGrantedScopes(context.Background()); !errors.Is(err, denied) {
		t.Fatalf("revoked scopes: %v", err)
	}
	if calls != 0 {
		t.Fatalf("host grants issued %d HTTP probes", calls)
	}
}
