package firstrun

// BluefinCLISelection separates setup intent from observed installed state.
// A late readiness probe must not overwrite an explicit choice; navigation
// must not repeat a successful application, but a failed application can retry.
type BluefinCLISelection struct {
	Selected bool
	Applied  bool
	observed bool
	chosen   bool
}

func NewBluefinCLISelection() BluefinCLISelection {
	return BluefinCLISelection{Applied: true}
}

func (s *BluefinCLISelection) Observe(enabled bool) {
	if s.chosen {
		return
	}
	s.observed = enabled
	s.Selected = enabled
	s.Applied = true
}

func (s *BluefinCLISelection) Choose(selected bool) {
	s.chosen = true
	s.Selected = selected
	s.Applied = selected == s.observed
}

func (s *BluefinCLISelection) Apply(enable, disable func() error) error {
	if s.Applied {
		return nil
	}
	apply := disable
	if s.Selected {
		apply = enable
	}
	if err := apply(); err != nil {
		return err
	}
	s.Applied = true
	s.observed = s.Selected
	return nil
}
