package policy

// AddRules installs extra rules after the built-in ones. It lets a feature
// outside this package contribute a rule that needs state of its own, such
// as whether the session has read suspicious tool output.
func (e *Engine) AddRules(rules ...Rule) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.rules = append(e.rules, rules...)
}
