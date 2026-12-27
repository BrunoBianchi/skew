package childenv

import "syscall"

// Protect impede que os processos filhos, que são do mesmo usuário, leiam o ambiente deste em
// /proc/<pid>/environ. Tirar um segredo só do ambiente deles não bastaria.
func Protect() {
	syscall.RawSyscall(syscall.SYS_PRCTL, syscall.PR_SET_DUMPABLE, 0, 0)
}
