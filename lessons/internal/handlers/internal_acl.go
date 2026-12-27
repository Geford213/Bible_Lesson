package handlers

import (
	"net/http"

	"github.com/Quantum103/Tele_arch/shared/pkg/servicehttp"
)

// lessonsInternalRoutes scopes each private contract to its intended caller.
func lessonsInternalRoutes() []servicehttp.InternalServiceRoute {
	routes := []servicehttp.InternalServiceRoute{}
	add := func(caller, method, pattern string) {
		routes = append(routes, servicehttp.InternalServiceRoute{Caller: caller, Method: method, Pattern: pattern})
	}
	// Lessons Bot owns Telegram-mediated student learning actions and catalog reads.
	add("lessons_bot", http.MethodGet, "/internal/v1/lessons-bot/**")
	add("lessons_bot", http.MethodPost, "/internal/v1/lessons-bot/**")
	add("lessons_bot", http.MethodGet, "/internal/v1/catalog/**")
	add("lessons_bot", http.MethodGet, "/internal/v1/students/**")
	add("lessons_bot", http.MethodPost, "/internal/v1/students/**")

	// User Service uses Lessons only for referral metadata, student learning
	// aggregates and privacy requests. It does not get the draft-import API.
	add("user-service", http.MethodGet, "/internal/v1/catalog/courses/{courseID}/lessons/{lessonID}")
	add("user-service", http.MethodPost, "/internal/v1/lessons/students/progress/summary")
	add("user-service", http.MethodGet, "/internal/v1/lessons/students/{studentID}/cabinet")
	add("user-service", http.MethodPost, "/internal/v1/lessons/privacy/export")
	add("user-service", http.MethodPost, "/internal/v1/lessons/privacy/delete")

	// The importer has one narrowly defined authoring capability.
	add("importdocx", http.MethodPost, "/internal/v1/lessons/courses/{courseID}/authoring/import-draft")
	return routes
}
