package pair

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/mydevmachine/devmachine/internal/auth"
)

func keyLine(t *testing.T) string {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sp, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sp)))
}

func store(t *testing.T) (*Store, *time.Time) {
	t.Helper()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	return s, &now
}

func TestATicketWorksOnceForTheKeyThatBringsIt(t *testing.T) {
	s, _ := store(t)
	ticket, _ := NewTicketValue()
	if _, err := s.NewTicket("mac", Hash(ticket), auth.Principal, "phone", 0); err != nil {
		t.Fatal(err)
	}
	key := keyLine(t)
	r, err := s.Redeem(ticket, "", "", key, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.Name != "phone" || r.State != Pending || r.Ticket != Hash(ticket) || r.Fingerprint == "" || r.Role != auth.Principal {
		t.Fatalf("got %+v", r)
	}
	if _, err := s.Redeem(ticket, "", "", keyLine(t), nil); !errors.Is(err, ErrNoTicket) {
		t.Fatalf("a used ticket worked again: %v", err)
	}
	if _, err := s.Redeem("guess", "x", "", keyLine(t), nil); !errors.Is(err, ErrNoTicket) {
		t.Fatalf("an unknown ticket worked: %v", err)
	}
}

func TestATicketExpiresAndANewOneReplacesTheUnused(t *testing.T) {
	s, now := store(t)
	first, _ := NewTicketValue()
	second, _ := NewTicketValue()
	if _, err := s.NewTicket("mac", Hash(first), auth.Principal, "", time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, err := s.NewTicket("mac", Hash(second), auth.Principal, "", time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Redeem(first, "a", "", keyLine(t), nil); !errors.Is(err, ErrNoTicket) {
		t.Fatalf("the replaced ticket worked: %v", err)
	}
	*now = now.Add(2 * time.Minute)
	if _, err := s.Redeem(second, "a", "", keyLine(t), nil); !errors.Is(err, ErrNoTicket) {
		t.Fatalf("an expired ticket worked: %v", err)
	}
}

func TestOnlyAPrincipalTicketWithASaneLifeIsMade(t *testing.T) {
	s, _ := store(t)
	ticket, _ := NewTicketValue()
	if _, err := s.NewTicket("mac", Hash(ticket), auth.Sentinel, "", 0); err == nil {
		t.Fatal("a machine's ticket without the machine was made")
	}
	if _, err := s.NewTicket("mac", Hash(ticket), "root", "x", 0); err == nil {
		t.Fatal("a ticket for an unknown role was made")
	}
	if _, err := s.NewTicket("mac", Hash(ticket), auth.Principal, "", 48*time.Hour); err == nil {
		t.Fatal("a two-day ticket was made")
	}
	if _, err := s.NewTicket("mac", "abc", auth.Principal, "", 0); err == nil {
		t.Fatal("a ticket without a real hash was made")
	}
}

func TestARequestIsAnsweredOnceAndExpiresUnanswered(t *testing.T) {
	s, now := store(t)
	ticket, _ := NewTicketValue()
	_, _ = s.NewTicket("mac", Hash(ticket), auth.Principal, "", time.Minute)
	r, _ := s.Redeem(ticket, "phone", "", keyLine(t), nil)
	if got, err := s.Decide(r.ID, "mac", true); err != nil || got.State != Approved || got.By != "mac" {
		t.Fatalf("got %+v %v", got, err)
	}
	if _, err := s.Decide(r.ID, "mac", false); !errors.Is(err, ErrAnswered) {
		t.Fatalf("answered twice: %v", err)
	}
	other, _ := NewTicketValue()
	_, _ = s.NewTicket("mac", Hash(other), auth.Principal, "", time.Minute)
	late, _ := s.Redeem(other, "laptop", "", keyLine(t), nil)
	*now = now.Add(20 * time.Minute)
	if got, _ := s.Get(late.ID); got.State != Expired {
		t.Fatalf("an unanswered request is %s", got.State)
	}
	if len(s.Pending()) != 0 {
		t.Fatal("an expired request still waits")
	}
}

func TestARevokedKeyStaysRevokedAcrossARestartAndItsRequestsEnd(t *testing.T) {
	dir := t.TempDir()
	s, _ := Open(dir)
	ended := false
	forget, ok := s.Track("SHA256:x", time.Time{}, func() { ended = true })
	if !ok {
		t.Fatal("a key nobody revoked was refused")
	}
	defer forget()
	if err := s.Revoke("SHA256:x", time.Time{}); err != nil {
		t.Fatal(err)
	}
	if !ended {
		t.Fatal("the key's open request went on")
	}
	again, _ := Open(dir)
	if !again.Revoked("SHA256:x") {
		t.Fatal("a restart forgot the revocation")
	}
	if _, ok := again.Track("SHA256:x", time.Time{}, func() {}); ok {
		t.Fatal("a revoked key was let in")
	}
}

func TestALinkReadsBack(t *testing.T) {
	l := Link{Hub: "http://203.0.113.7:7533", HubKey: "SHA256:abc", Ticket: "t-1", Secret: "c-1"}
	got, err := ParseLink(l.String())
	if err != nil || got != l {
		t.Fatalf("got %+v %v", got, err)
	}
	for _, bad := range []string{"https://example.com", "devmachine://pair?hub=ftp://x&key=SHA256:a&t=1", "devmachine://pair?hub=http://x&t=1", "devmachine://pair?hub=http://x&key=SHA256:a&t=1"} {
		if _, err := ParseLink(bad); err == nil {
			t.Fatalf("%q read as a link", bad)
		}
	}
}

func TestTheCodeComesFromTheLinksSecretAndTheKey(t *testing.T) {
	a, b := keyLine(t), keyLine(t)
	code := func(secret, key string, role auth.Role, name string) string { return Code(secret, key, role, name) }
	p := auth.Principal
	if code("s1", a, p, "x") != code("s1", a+"\n", p, "x") || code("s1", a, p, "x") == code("s1", b, p, "x") || len(code("s1", a, p, "x")) != 7 {
		t.Fatalf("codes %q %q", code("s1", a, p, "x"), code("s1", b, p, "x"))
	}
	if code("s1", a, p, "x") == code("s2", a, p, "x") {
		t.Fatal("another secret made the same code")
	}
	if code("s1", a, p, "x") == code("s1", a, p, "y") || code("s1", a, p, "x") == code("s1", a, auth.Sentinel, "x") {
		t.Fatal("another name or role made the same code")
	}
}

func TestTheNameIsTheTicketsElseAskedForElseTheDevicesOwn(t *testing.T) {
	s, _ := store(t)
	for _, c := range []struct{ ticketName, asked, own, want string }{
		{"phone", "", "laptop", "phone"},
		{"phone", "tablet", "laptop", "phone"},
		{"", "tablet", "laptop", "tablet"},
		{"", "", "laptop", "laptop"},
	} {
		ticket, _ := NewTicketValue()
		if _, err := s.NewTicket("mac-"+c.want, Hash(ticket), auth.Principal, c.ticketName, 0); err != nil {
			t.Fatal(err)
		}
		r, err := s.Redeem(ticket, c.asked, c.own, keyLine(t), nil)
		if err != nil || r.Name != c.want {
			t.Fatalf("%+v: got %q %v", c, r.Name, err)
		}
	}
}

func TestAKeyTrustedAgainAfterItsRevocationIsLetBackIn(t *testing.T) {
	s, now := store(t)
	added := now.Add(-time.Hour)
	if err := s.Revoke("SHA256:x", time.Time{}); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Track("SHA256:x", added, func() {}); ok {
		t.Fatal("a key trusted before its revocation was let in")
	}
	forget, ok := s.Track("SHA256:x", now.Add(time.Minute), func() {})
	if !ok {
		t.Fatal("a key trusted again after its revocation was refused")
	}
	forget()
}

func TestAKeyRevokedWithItsTrustsTimeComesBackOnlyWithAnotherTrust(t *testing.T) {
	s, now := store(t)
	added := now.Add(2 * time.Hour)
	if err := s.Revoke("SHA256:x", added); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Track("SHA256:x", added, func() {}); ok {
		t.Fatal("the trust that was revoked let the key in, because its time was ahead")
	}
	forget, ok := s.Track("SHA256:x", now.Add(time.Minute), func() {})
	if !ok {
		t.Fatal("a key trusted again was refused")
	}
	forget()
}

func TestAKeysTrustDatedAheadOfTheHubDoesNotOutrunItsRevocation(t *testing.T) {
	s, now := store(t)
	if err := s.Revoke("SHA256:x", time.Time{}); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Track("SHA256:x", now.Add(time.Hour), func() {}); ok {
		t.Fatal("a trust dated an hour ahead was let in")
	}
}

func TestARevocationTheFirstVersionKeptStillReads(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "pair-revoked.json"), []byte(`{"SHA256:x":"2026-01-02T03:04:05Z"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir)
	if err != nil || !s.Revoked("SHA256:x") {
		t.Fatalf("got %v", err)
	}
}

func TestANameOrKeyAlreadyTrustedLeavesTheTicketUnspent(t *testing.T) {
	s, _ := store(t)
	ticket, _ := NewTicketValue()
	_, _ = s.NewTicket("mac", Hash(ticket), auth.Principal, "", 0)
	refuse := func(name, _ string) error {
		if name == "mac" {
			return ErrTaken
		}
		return nil
	}
	if _, err := s.Redeem(ticket, "mac", "", keyLine(t), refuse); !errors.Is(err, ErrTaken) {
		t.Fatalf("a trusted name was taken: %v", err)
	}
	if _, err := s.Redeem(ticket, "phone", "", keyLine(t), refuse); err != nil {
		t.Fatalf("the ticket was spent on the refused try: %v", err)
	}
}

func TestADevicesTicketAndAMachinesLiveSideBySide(t *testing.T) {
	s, _ := store(t)
	device, _ := NewTicketValue()
	machine, _ := NewTicketValue()
	_, _ = s.NewTicket("mac", Hash(device), auth.Principal, "", 0)
	if _, err := s.NewTicket("mac", Hash(machine), auth.Sentinel, "acme-01", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Redeem(device, "phone", "", keyLine(t), nil); err != nil {
		t.Fatalf("the machine's ticket replaced the device's: %v", err)
	}
	r, err := s.Redeem(machine, "other", "", keyLine(t), nil)
	if err != nil || r.Name != "acme-01" || r.Role != auth.Sentinel {
		t.Fatalf("got %+v %v", r, err)
	}
}

func TestAMachinesLinkSaysSo(t *testing.T) {
	l := Link{Hub: "http://203.0.113.7:7533", HubKey: "SHA256:abc", Ticket: "t-1", Secret: "c-1", Machine: true}
	got, err := ParseLink(l.String())
	if err != nil || got != l {
		t.Fatalf("got %+v %v", got, err)
	}
	if _, err := ParseLink(strings.Replace(l.String(), "as=machine", "as=robot", 1)); err == nil {
		t.Fatal("a link joining as something unknown was read")
	}
}

func TestTwoRequestsForOneNameAreNotBothApproved(t *testing.T) {
	s, _ := store(t)
	var ids []string
	for i := 0; i < 2; i++ {
		ticket, _ := NewTicketValue()
		_, _ = s.NewTicket("mac"+string(rune('a'+i)), Hash(ticket), auth.Sentinel, "acme-01", 0)
		r, err := s.Redeem(ticket, "", "", keyLine(t), nil)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, r.ID)
	}
	if _, err := s.Decide(ids[0], "maca", true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Decide(ids[1], "macb", true); !errors.Is(err, ErrTaken) {
		t.Fatalf("a second request for acme-01 was approved: %v", err)
	}
}
