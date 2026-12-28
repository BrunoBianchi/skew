// Package version identifica o binário em execução.
package version

import "runtime/debug"

// value é definido no build de release.
var value = ""

// Name devolve o nome do programa com a versão.
func Name(program string) string {
	v := value
	if v == "" {
		v = "dev"
		if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
			v = info.Main.Version
		}
	}
	return program + " " + v
}
