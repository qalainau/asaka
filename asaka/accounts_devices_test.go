package asaka_test

import (
	"context"
	"errors"
	"testing"

	"github.com/qalainau/asaka/asaka"
	"go.laravel.com/auth"
	"go.laravel.com/eventtest"
	"go.laravel.com/laraveltest"
)

func TestAccountsDeviceSignOut(t *testing.T) {
	for _, refuse := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "refused"}[refuse], func(t *testing.T) {
			c, _, u := acSetup(t, false, func(p *asaka.Panel) {
				cfg := asaka.Accounts[AcUser]{}
				if refuse {
					cfg.OtherDevicesAllowed = func(context.Context, *AcUser) error { return errors.New("shared login") }
				}
				asaka.WithAccounts(p, cfg)
			})
			events := eventtest.New(c)
			other := c.NewBrowser().WithoutRedirects()
			var remember string
			for _, device := range []*laraveltest.Client{c, other} {
				res := device.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "password", "remember": true}).AssertOK()
				if device == other {
					remember = res.Cookie("remember_web").Value
				}
			}
			c.PostJSON("/accounts/profile/other-devices", map[string]any{"current_password": "wrong"}).AssertStatus(422)
			other.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").GetJSON("/accounts").AssertOK()
			res := c.PostJSON("/accounts/profile/other-devices", map[string]any{"current_password": "password"})
			if refuse {
				res.AssertStatus(422).AssertSee("shared login")
				events.AssertNotDispatched[auth.OtherDevicesLoggedOut[AcUser]]()
				other.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").GetJSON("/accounts").AssertOK()
				c.NewBrowser().WithCookie("remember_web", remember).WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").GetJSON("/accounts").AssertOK()
			} else {
				res.AssertOK().AssertSee("Signed out of your other devices.")
				events.AssertDispatchedTimes[auth.OtherDevicesLoggedOut[AcUser]](1)
				events.AssertNotDispatched[auth.PasswordUpdated[AcUser]]()
				other.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").GetJSON("/accounts").AssertUnauthorized()
				c.NewBrowser().WithCookie("remember_web", remember).WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").GetJSON("/accounts").AssertUnauthorized()
			}
			c.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").GetJSON("/accounts").AssertOK()
		})
	}
}

func TestAccountsLogoutKeepsOtherRememberCookie(t *testing.T) {
	c, _, u := acSetup(t, false, nil)
	other := c.NewBrowser()
	c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "password", "remember": true}).AssertOK()
	res := other.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "password", "remember": true}).AssertOK()
	remember := res.Cookie("remember_web")
	if remember == nil {
		t.Fatal("missing remember cookie")
	}
	c.PostJSON("/accounts/logout", nil).AssertOK()
	c.NewBrowser().WithCookie(remember.Name, remember.Value).WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").GetJSON("/accounts").AssertOK()
}
