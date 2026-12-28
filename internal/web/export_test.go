package web

// SetBarrioMin cambia el umbral de indexación de los barrios durante un test.
func SetBarrioMin(n int) (restore func()) {
	old := barrioMinListings
	barrioMinListings = n
	return func() { barrioMinListings = old }
}

// FillContributionSlots ocupa todo el cupo de aportes simultáneos, como si
// hubiera otros aportes validándose, hasta que se llama a release.
func FillContributionSlots(s *Server) (release func()) {
	for range cap(s.contribIngest) {
		s.contribIngest <- struct{}{}
	}
	return func() {
		for range cap(s.contribIngest) {
			<-s.contribIngest
		}
	}
}
