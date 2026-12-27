// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"filippo.io/age"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

const savedMain = "shop.example.org"

// certifiedShop is a public site with two further names and one certificate for
// the main name and one of them.
func certifiedShop(t *testing.T) (SiteManager, site.Site, age.Identity) {
	t.Helper()
	m, _, identity := deploymentLabKey(t, 32)
	short, long := certificateWait, nameWait
	certificateWait, nameWait = 0, 0
	t.Cleanup(func() { certificateWait, nameWait = short, long })
	lab := &routeLab{testRoutes: m.router.(*testRoutes)}
	m.router = lab
	onlineFiles(t, m, savedMain, "public")
	s, err := m.recorded(savedMain)
	must(t, err)
	must(t, m.writeSite(savedMain, func(db *inventory.Store, s site.Site) error {
		_, err := m.applyRoute(t.Context(), db, s, routeEdit{operation: namesOp, route: &site.Route{Code: 308, Names: []site.Name{{Name: "www.example.org", Serves: true}, {Name: "old.example.org"}}}})
		return err
	}))
	s = byID(t, m, s.ID)
	in := entered(t, savedMain, "www.example.org")
	in.All, in.Names = false, []string{savedMain, "www.example.org"}
	s = lab.done(t, m, s, management.InstallCertificate, in)
	return m, s, identity
}

func onlineFiles(t *testing.T, m SiteManager, domain, mode string) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	must(t, os.WriteFile(filepath.Join(dir, "index.html"), []byte("shop"), 0600))
	_, err = m.Create(site.Spec{Type: "static", Domain: domain, Health: "/"})
	must(t, err)
	c, err := m.Prepare(t.Context(), domain, "static", dir, 0, false)
	must(t, err)
	must(t, m.Activate(t.Context(), domain, c.ID, mode, 0))
}

func (m SiteManager) waitingNames(t *testing.T, s site.Site) (w inventory.WaitingNames) {
	t.Helper()
	must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) (err error) {
		w, err = db.WaitingNames(s)
		return
	}))
	return w
}

func cutover(t *testing.T, m SiteManager, domain string) (CutoverPlan, error) {
	t.Helper()
	p, err := m.Cutover(t.Context(), domain, "")
	must(t, err)
	return m.Cutover(t.Context(), domain, p.Confirmation)
}

// A restored site answers only under its private name. With its real name its
// other names and its certificate come back too.
func TestRestoreNamesOnNewServer(t *testing.T) {
	src, s, identity := certifiedShop(t)
	r, _, data := openBackup(t, src, identity, "")
	if bytes.Contains(data, []byte("PRIVATE KEY")) {
		t.Fatal("the backup shows the key")
	}
	target, run := restoreFixture(t, src, r.ID, data)
	lab := &routeLab{testRoutes: target.router.(*testRoutes)}
	target.router = lab
	plan, err := run("")
	must(t, err)
	_, err = run(plan.Confirmation)
	must(t, err)
	copied := byID(t, target, s.ID)
	if !copied.Recovery || copied.Route != nil && len(copied.Route.Names)+len(copied.Route.Certificates) > 0 || len(lab.files) != 0 {
		t.Fatalf("active before the cutover: %+v", copied.Route)
	}
	done, err := cutover(t, target, copied.Domain)
	must(t, err)
	if len(done.Returned.Names) != 2 || len(done.Returned.Dropped)+len(done.Returned.Automatic) != 0 {
		t.Fatalf("%+v", done.Returned)
	}
	target.sameNames(t, s, lab)
}

func (m SiteManager) sameNames(t *testing.T, source site.Site, lab *routeLab) {
	t.Helper()
	s, err := m.recorded(savedMain)
	must(t, err)
	if s.Route == nil || s.Route.Code != 308 || !slices.Equal(s.Route.Names, source.Route.Names) || len(s.Route.Certificates) != 1 {
		t.Fatalf("%+v", s.Route)
	}
	got, want := s.Route.Certificates[0], source.Route.Certificates[0]
	if got.Fingerprint != want.Fingerprint || !slices.Equal(got.Names, want.Names) || lab.files[got.ID] == "" {
		t.Fatalf("%+v", got)
	}
	if w := m.waitingNames(t, s); len(w.Names)+len(w.Certificates) != 0 {
		t.Fatalf("%+v", w)
	}
}

// One site from a backup gets its own certificate ID and key. Here the original
// is still on the same server.
func TestRestoreOneSiteWithNames(t *testing.T) {
	src, s, identity := certifiedShop(t)
	r, _, data := openBackup(t, src, identity, savedMain)
	path := filepath.Join(t.TempDir(), "site.tar")
	must(t, os.WriteFile(path, data, 0600))
	restore := func(m SiteManager, name string) (site.Site, error) {
		var plan ImportPlan
		var err error
		for range 2 {
			if plan, err = m.RestoreSite(t.Context(), r.ID, path, name, plan.Confirmation, bytes.NewReader(read(t, src.host.key()))); err != nil {
				return site.Site{}, err
			}
		}
		return m.recorded(name)
	}
	beside, err := restore(src, "beside.test")
	must(t, err)
	w := src.waitingNames(t, beside)
	if len(w.Names) != 2 || len(w.Certificates) != 1 || w.Code != 308 || w.Certificates[0].ID == s.Route.Certificates[0].ID || beside.Route != nil && len(beside.Route.Names) > 0 {
		t.Fatalf("%+v %+v", w, beside.Route)
	}
	if _, err = src.ReturnNames(t.Context(), beside.Domain); !errors.Is(err, site.ErrPrivate) {
		t.Fatal(err)
	}
	if now := byID(t, src, s.ID); !now.Equal(s) {
		t.Fatal("changed the original")
	}

	target, _, _ := deploymentLabKey(t, 32)
	lab := &routeLab{testRoutes: target.router.(*testRoutes)}
	target.router = lab
	_, err = restore(target, "copy.test")
	must(t, err)
	_, err = cutover(t, target, "copy.test")
	must(t, err)
	target.sameNames(t, s, lab)
}

// Another site took a name while the backup waited. The site returns without it.
func TestReturnWithoutTakenNames(t *testing.T) {
	src, s, identity := certifiedShop(t)
	r, _, data := openBackup(t, src, identity, "")
	target, run := restoreFixture(t, src, r.ID, data)
	lab := &routeLab{testRoutes: target.router.(*testRoutes)}
	target.router = lab
	plan, err := run("")
	must(t, err)
	_, err = run(plan.Confirmation)
	must(t, err)
	_, err = target.Create(site.Spec{Type: "static", Domain: "www.example.org", Health: "/"})
	must(t, err)
	done, err := cutover(t, target, byID(t, target, s.ID).Domain)
	must(t, err)
	// Its certificate lists the name that belongs to the other site now.
	if !slices.Equal(done.Returned.Names, []string{"old.example.org"}) || !slices.Equal(done.Returned.Dropped, []string{"www.example.org"}) || !slices.Equal(done.Returned.Automatic, []string{savedMain}) {
		t.Fatalf("%+v", done.Returned)
	}
	now := byID(t, target, s.ID)
	if len(now.Route.Names) != 1 || len(now.Route.Certificates) != 0 || len(lab.files) != 0 {
		t.Fatalf("%+v", now.Route)
	}
}

// The names fail to return after the cutover. The site stays online under its
// main name, and the names still wait.
func TestReturnNamesFails(t *testing.T) {
	src, s, identity := certifiedShop(t)
	r, _, data := openBackup(t, src, identity, "")
	target, run := restoreFixture(t, src, r.ID, data)
	lab := &routeLab{testRoutes: target.router.(*testRoutes), rules: errors.New("wrong answer")}
	target.router = lab
	plan, err := run("")
	must(t, err)
	_, err = run(plan.Confirmation)
	must(t, err)
	if _, err = cutover(t, target, byID(t, target, s.ID).Domain); err == nil {
		t.Fatal("hid the failure")
	}
	now := byID(t, target, s.ID)
	if now.Domain != savedMain || now.Recovery || len(target.waitingNames(t, now).Names) != 2 || len(lab.files) != 0 {
		t.Fatalf("%+v %v", now, lab.files)
	}
	lab.rules = nil
	back, err := target.ReturnNames(t.Context(), savedMain)
	must(t, err)
	if len(back.Names) != 2 {
		t.Fatalf("%+v", back)
	}
	target.sameNames(t, s, lab)
}

// A deleted site keeps no key and no name.
func TestDeleteSiteWithCertificate(t *testing.T) {
	m, s, _ := certifiedShop(t)
	must(t, m.Delete(t.Context(), s.Domain, Confirmation(s)))
	if n := m.keys(t); n != 0 || len(m.router.(*routeLab).files) != 0 {
		t.Fatal("kept a key", n)
	}
	must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		for _, name := range []string{savedMain, "www.example.org", "old.example.org"} {
			if taken, err := db.DomainTaken(t.Context(), name); err != nil || taken {
				t.Error(name, taken, err)
			}
		}
		return nil
	}))
}

// While the names of a restored site wait, somebody adds one that its
// certificate lists too. It goes along when the certificate returns.
func TestReturnedCertificateTakesItsNames(t *testing.T) {
	src, s, identity := certifiedShop(t)
	s = src.router.(*routeLab).done(t, src, s, management.InstallCertificate, entered(t, savedMain, "www.example.org", "old.example.org", "extra.example.org"))
	r, _, data := openBackup(t, src, identity, "")
	target, run := restoreFixture(t, src, r.ID, data)
	lab := &routeLab{testRoutes: target.router.(*testRoutes), rules: errors.New("wrong answer")}
	target.router = lab
	plan, err := run("")
	must(t, err)
	_, err = run(plan.Confirmation)
	must(t, err)
	if _, err = cutover(t, target, byID(t, target, s.ID).Domain); err == nil {
		t.Fatal("hid the failure")
	}
	lab.rules = nil
	must(t, target.writeSite(savedMain, func(db *inventory.Store, s site.Site) error {
		route := changedRoute(s, management.AddNames, named("serve", "extra.example.org"))
		_, err := target.applyRoute(t.Context(), db, s, routeEdit{operation: namesOp, route: &route})
		return err
	}))
	_, err = target.ReturnNames(t.Context(), savedMain)
	must(t, err)
	want := []string{"extra.example.org", "old.example.org", savedMain, "www.example.org"}
	if c := byID(t, target, s.ID).Route.Certificates; len(c) != 1 || !slices.Equal(c[0].Names, want) {
		t.Fatalf("%+v", c)
	}
}
