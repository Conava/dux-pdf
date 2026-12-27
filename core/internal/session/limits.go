package session

import "time"

// Unhurried makes the wait for a drive so long that a slow machine is never taken for one that hangs. It is for tests,
// and has to be called before a store is used.
func Unhurried() { answerLimit = time.Hour }
