package diagnostics

import (
	"os"
	"strings"
	"sync"

	"github.com/microsoft/TypeScript/tsc/internal/json"
	"golang.org/x/text/language"
)

var matcher = language.NewMatcher([]language.Tag{
	language.English,
	language.MustParse("zh-CN"),
	language.MustParse("zh-TW"),
	language.MustParse("cs-CZ"),
	language.MustParse("de-DE"),
	language.MustParse("es-ES"),
	language.MustParse("fr-FR"),
	language.MustParse("it-IT"),
	language.MustParse("ja-JP"),
	language.MustParse("ko-KR"),
	language.MustParse("pl-PL"),
	language.MustParse("pt-BR"),
	language.MustParse("ru-RU"),
	language.MustParse("tr-TR"),
})

var localeFuncs = []func() map[Key]string{
	nil, // English (default)
	load("zh-CN"),
	load("zh-TW"),
	load("cs-CZ"),
	load("de-DE"),
	load("es-ES"),
	load("fr-FR"),
	load("it-IT"),
	load("ja-JP"),
	load("ko-KR"),
	load("pl-PL"),
	load("pt-BR"),
	load("ru-RU"),
	load("tr-TR"),
}

// load gives a function that reads the messages of a language from the directory loc beside the
// program. Without the file, messages stay in English.
func load(name string) func() map[Key]string {
	return sync.OnceValue(func() map[Key]string {
		exe, err := os.Executable()
		if err != nil {
			return nil
		}
		data, err := os.ReadFile(exe[:strings.LastIndexByte(exe, '/')] + "/loc/" + name + ".json")
		if err != nil {
			return nil
		}
		var result map[Key]string
		if err := json.Unmarshal(data, &result); err != nil {
			panic("failed to unmarshal locale data: " + err.Error())
		}
		return result
	})
}
