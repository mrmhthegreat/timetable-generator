# Users and roles

There are two ways to prove who you are, and they can be mixed.

- **People** sign in with a username and password (`/login`, or `POST /api/auth/login` for a token).
- **Scripts** use an API key: the admin key (`ADMIN_KEY`) or an institution's own key, shown once when the institution is created and valid for that institution only.

## Roles

| Role | Can |
|---|---|
| **viewer** | Look at everything in their institution, and download |
| **editor** | Also change data, import, generate and edit by hand |
| **owner** | Also approve, change settings, manage that institution's people, and read the audit trail |
| **admin** | Everything, in every institution (belongs to none) |

People belong to one institution. An owner cannot create administrators, cannot see another institution (they get "not found") and cannot lock themselves out. Switching someone off, or changing their password, signs them out everywhere immediately.

## Creating users

```bash
timetable create-user -username you -role admin
timetable create-user -username ali -role editor -institution 1 -display-name "Ali Khan"
```

For scripts, set `TIMETABLE_PASSWORD` instead of typing it. In Docker, `ADMIN_USER` and `ADMIN_PASSWORD` create the first administrator at start-up if it does not exist.

## Resetting a password

**By email** (when the server has SMTP set up, see [Deployment](deployment.html)): on the sign-in page choose *Forgot your password?* and enter the username or email. A one-hour, single-use link is emailed. The page always gives the same answer, so it cannot be used to find out who has an account, and requests are rate limited per address and per account. Give people an email address with `"email"` when creating or updating them (or `timetable create-user -email ...`).

**By an administrator or owner**, always available:

```bash
curl -X PATCH localhost:8080/api/institutions/1/users/7 \
  -H "Authorization: Bearer $ADMIN_KEY" -H "Content-Type: application/json" \
  -d '{"new_password":"a-new-long-password"}'
```

Administrators can use `/api/users/:uid` instead. Either way the person is signed out everywhere.

## Two-factor sign-in

Anyone can use time-based codes from Google Authenticator, Microsoft Authenticator, Aegis, 1Password and similar apps. It is switched on from the server's command line, so it cannot be turned on by someone who has only stolen a password:

```bash
timetable 2fa-enable -username you      # prints a setup key, asks for the first code to confirm
timetable 2fa-disable -username you     # lost phone
```

The sign-in page then needs the 6-digit code too (API: send `"code"` with the login). A code works once, and wrong codes count towards the lockout. A password reset by email does not turn two-factor off. Owners and administrators can also send `{"disable_2fa": true}` when updating a user.

## Security built in

- Passwords are stored as bcrypt hashes (8 to 72 characters).
- Login tokens are random and only their hash is stored.
- Five wrong passwords (or wrong codes) lock that account for 15 minutes, shared between the API and the web page. An unknown username takes as long to refuse as a real one.
- Web forms carry a CSRF token. The session cookie is HttpOnly and SameSite=Lax (and Secure over HTTPS).
- `?next=` redirects only to the same site.
- Every important action is in the audit trail (`GET /institutions/:id/audit`).
- **Put it behind HTTPS** (Caddy or nginx) if it leaves your own network.

## Private pages

Timetable pages are public by default, like a notice board. `PATCH /institutions/:id {"public_pages": false}` makes an institution's pages and downloads require a sign-in by someone who belongs to it.
