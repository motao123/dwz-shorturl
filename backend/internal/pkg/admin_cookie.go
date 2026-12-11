package pkg

// Cookie names and path for the admin console's HttpOnly session transport.
// Admin tokens used to live in localStorage, where any XSS could exfiltrate a
// super_admin credential. Keeping them in HttpOnly cookies removes that path;
// Bearer tokens remain accepted in the middleware for non-browser API clients.
const (
	AdminTokenCookie   = "dwz_admin_token"
	AdminRefreshCookie = "dwz_admin_refresh"
	AdminCookiePath    = "/admin/api"
)
