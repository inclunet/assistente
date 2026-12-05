// Package pathpattern compara padrões com caminhos relativos sem consultar o disco.
package pathpattern

import (
	"path"
	"strings"
)

// Match compara componentes inteiros. O último ** pode absorver
// mais um diretório quando o sufixo não casar, sem recursão nem expansão.
func Match(pattern []string, rel string) bool {
	parts := strings.Split(rel, "/")
	i, j := 0, 0
	star, consumed := -1, 0
	for j < len(parts) {
		if i < len(pattern) {
			if pattern[i] == "**" {
				star, consumed = i, j
				i++
				continue
			}
			if ok, _ := path.Match(pattern[i], parts[j]); ok {
				i++
				j++
				continue
			}
		}
		if star < 0 {
			return false
		}
		consumed++
		i, j = star+1, consumed
	}
	for i < len(pattern) && pattern[i] == "**" {
		i++
	}
	return i == len(pattern)
}
