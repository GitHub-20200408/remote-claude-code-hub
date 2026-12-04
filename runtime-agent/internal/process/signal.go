package process

import "os"

func startedSignal(process *Process) error {
	return process.native.Signal(os.Interrupt)
}

func startedKill(process *Process) error {
	return process.native.Kill()
}
