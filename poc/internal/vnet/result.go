package vnet

// StepResult is what a Device reported for one plan step: OK when
// the step landed, Err when it failed and the Driver stopped there.
// It lives here, next to the Step it reports on, so the verification
// side (#47) can read a plan's history without importing the Driver.
type StepResult struct {
	Step Step
	OK   bool
	Err  error
}
