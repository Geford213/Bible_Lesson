package middleware

import "net/http"

// SecurityHeaders applies conservative response headers to JSON and Mini App APIs.
func SecurityHeaders(next http.Handler)http.Handler{
 return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  w.Header().Set("X-Content-Type-Options","nosniff")
  w.Header().Set("Referrer-Policy","strict-origin-when-cross-origin")
  w.Header().Set("Permissions-Policy","camera=(), microphone=(), geolocation=()")
  next.ServeHTTP(w,r)
 })
}
