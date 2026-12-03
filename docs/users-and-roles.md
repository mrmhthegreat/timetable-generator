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

Email-based reset is not built in. An owner or administrator resets a password with:

```bash
curl -X PATCH localhost:8080/api/institutions/1/users/7 \
  -H "Authorization: Bearer $ADMIN_KEY" -H "Content-Type: application/json" \
  -d '{"new_password":"a-new-long-password"}'
```

Administrators can use `/api/users/:uid` instead.

## Security built in

- Passwords are stored as bcrypt hashes (8 to 72 characters).
- Login tokens are random and only their hash is stored.
- Five wrong passwords lock that account for 15 minutes, shared between the API and the web page. An unknown username takes as long to refuse as a real one.
- Web forms carry a CSRF token. The session cookie is HttpOnly and SameSite=Lax (and Secure over HTTPS).
- `?next=` redirects only to the same site.
- Every important action is in the audit trail (`GET /institutions/:id/audit`).
- **Put it behind HTTPS** (Caddy or nginx) if it leaves your own network.

## Private pages

Timetable pages are public by default, like a notice board. `PATCH /institutions/:id {"public_pages": false}` makes an institution's pages and downloads require a sign-in by someone who belongs to it.
