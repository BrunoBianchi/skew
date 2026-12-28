//go:build !linux

package childenv

// Protect não é necessário aqui: só o Linux expõe o ambiente dos processos em /proc.
func Protect() {}
