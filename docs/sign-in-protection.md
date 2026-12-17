# Sign-in protection (v0.59)

These defenses apply to panels configured with `WithAccounts`.

## Layers and configuration

The existing email+IP and user+IP limits allow five attempts per minute; the
IP-wide limit allows sixty. They reduce guesses from one source.

The account failure counter spans source IPs and defaults to twenty failed
passwords per hour. It counts existing accounts by user ID and unknown addresses
by normalized email. Both receive the same response once limited, including a
link from the login form to password reset. The twenty-first attempt receives
HTTP 429. This reduces distributed guessing without permanently locking out an
owner: a completed email password reset clears the counter, as does successful
login.

```go
asaka.WithAccounts(admin, asaka.Accounts[models.User]{
    AccountFailureLimit: 20, // zero: default; negative: disable
    AccountFailureWindow: time.Hour, // zero: default
    RequireTwoFactor: true, // optional
    TwoFactorIssuer: "Example Admin", // optional; default: panel title
    // optional: refuse confirming 2FA for some users, such as a shared demo account
    TwoFactorAllowed: func(ctx context.Context, u *models.User) error {
        if u.Email == "demo@example.com" {
            return errors.New("The demo account cannot turn on two-factor authentication.")
        }
        return nil
    },
})
```

Password spraying tries one password against many accounts. Enable a warning
when both the failure and distinct-email thresholds are reached:

```go
admin.WithExternalNotifiers(notifier).WithLoginAttackAlerts(asaka.LoginAttackAlerts{
    Window: 10 * time.Minute,
    Failures: 50,
    DistinctAccounts: 10,
    Cooldown: time.Hour,
})
```

Zero values use the defaults shown. Missing external notifiers are a
configuration error. Failed and rate-limited logins both feed the detector.
It sends a background external notification and logs a warning with counts,
the window and the five largest source IP counts. Passwords are never included.
Alert windows and cooldowns are local to each panel instance in one process;
replicas do not aggregate their alerts. Account and challenge limits use the
application's configured rate-limit cache, which should be shared across replicas.

## Two-factor setup and login

Run the package migrations when upgrading. The new
`2026_12_16_000002_create_asaka_two_factor_table` migration creates
`asaka_two_factor`, with textual user IDs supporting integer, UUID and ULID keys.
Keep the application encryption key safe and include it in your recovery plan.

When building copied UI stubs with your own Vite setup, install the MIT QR dependency with
`npm install qrcode-generator`. The embedded bundle already includes it.

In Profile → Security, choose Enable, scan the QR code in an authenticator
(or enter the displayed secret), and confirm a current code. An unfinished
setup is not enforced. `TwoFactorAllowed`, when set, is asked before a setup is confirmed; its error is shown under the code field and the setup stays unconfirmed. Secrets are encrypted through Laravel for Go's `crypt`.
TOTP uses SHA1, six digits, thirty-second steps and one step of clock tolerance
in either direction. Used steps cannot be reused; synchronize server clocks.

After a correct password, confirmed users receive a five-minute pending login
rather than an authenticated session. Enter a TOTP or switch to a recovery
code. Challenges allow five attempts per minute per pending user across IPs;
invalid codes also count toward the account failure counter.
A new password login clears any previous pending login.
With login logs enabled, invalid challenges have reason `two_factor_invalid`.

Save the eight ten-character recovery codes when they are displayed. They are
stored as hashes, displayed only on generation, and each works once.
Regeneration requires the current password or a fresh TOTP code and replaces
all previous recovery codes. Disabling requires the current password.

`RequireTwoFactor` redirects signed-in users without confirmed setup to
`/profile#security`. The profile, its two-factor endpoints and logout remain
available. This applies to session-authenticated panel pages; API and MCP
tokens are unaffected and need their own issuance and access policies.

## Recovery and scope

Password resets clear the failure counter but preserve two-factor setup.
Use a recovery code if the authenticator is lost. If all recovery codes are
lost, an administrator must verify ownership through an appropriate independent
process, then delete the user's `asaka_two_factor` row. Required enrollment will
direct the owner to set up again on their next password login.

These layers do not provide breached-password checks, phishing-resistant
authentication, upstream identity-provider protection, or network-level abuse
filtering. Protect mail accounts and external notification destinations, use
TLS, and choose cache and session stores appropriate for your deployment.

## Listening to sign-in events (v0.61)

`WithAccounts` dispatches Laravel for Go's auth events, so you can log or alert on panel sign-ins with an ordinary listener:

| Event | When |
| --- | --- |
| `auth.LoginFailed[U]` | Wrong password, unknown email (`User` is nil) or wrong two-factor code. |
| `auth.LoginThrottled` | The IP limit, the per-email limit or the account failure limit refused an attempt. `RetryAfter` says how long. |
| `auth.CredentialsValidated[U]` | The password was correct (before the two-factor step, if any). |
| `auth.LoggedIn[U]` | A session was created: after the password, or after the two-factor code when two-factor is on. |
| `auth.Registered[U]` | Self-registration created an account. |

Laravel for Go also dispatches `LoggedOut`, `PasswordResetLinkSent`, `PasswordReset`, `EmailVerified` and `OtherDevicesLoggedOut` from the calls Asaka makes. A listener's error or panic is reported and never blocks sign-in. Events never carry the password.

```go
laravel.Listen(func(ctx context.Context, e auth.LoginThrottled) error {
    slog.WarnContext(ctx, "panel sign-in throttled", "login", e.Login, "ip", e.IP, "retry_after", e.RetryAfter)
    return nil
}),
```
