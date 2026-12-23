package prompts

import (
	"embed"

	"github.com/Shemistan/taskcheck/roles"
)

//go:embed *.txt
var files embed.FS

func read(name string) string {
	body, err := files.ReadFile(name + ".txt")
	if err != nil {
		panic(err)
	}
	return string(body)
}

var CommonReview = read("review")

var Review = func() map[string]string {
	common := CommonReview
	result := map[string]string{}
	for id, r := range roles.Builtin {
		result[id] = common + "\n" + r.Instructions + "\n" + read(id) + "\nМинимальное доказательство — " + r.Evidence
	}
	return result
}()

var Service = map[string]string{
	"skeptic":                "Проверь альтернативное объяснение. Опровергай гипотезу только со ссылкой на конкретный выданный фрагмент в counter_evidence. При нехватке данных оставь unresolved и укажи недостающее наблюдение.",
	"arbiter":                "Независимо сопоставь гипотезу, возражение и фрагменты. Укажи ID доказательств. При недостатке данных оставь unresolved. Не приписывай коду наблюдаемое поведение.",
	"requirements-extractor": "Раздели требования на проверяемые эффекты. Приведи дословные цитаты с полуинтервалами UTF-8 и строками. Не придумывай требований. Отдельно запиши вопросы. Для наблюдаемого эффекта укажи effect_type по схеме. Когда условие ограничено ролью пользователя, укажи её идентификатор в given.",
	"requirements-auditor":   "Независимо разбери каждое действие и ограничение. Свяжи фрагменты и критерии в обе стороны. Отметь пропуски, дубли и неоднозначность с обоснованием.",
	"planner":                read("planner"),
}
