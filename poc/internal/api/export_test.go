package api

// Clients returns the number of event stream clients.
func Clients(s *Server) int { return s.hub.count() }
