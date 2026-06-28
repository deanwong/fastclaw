package session

// SetTurnID binds the current top-level turn to this Session so
// Session store writes that rebuild context internally can persist it.
func (s *Session) SetTurnID(turnID string) {
	s.mu.Lock()
	s.turnID = turnID
	s.mu.Unlock()
}
