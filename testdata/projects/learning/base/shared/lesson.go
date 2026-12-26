package shared

type Lesson struct {
	ID     string `json:"id"`
	Prompt string `json:"prompt"`
}

var Practice = Lesson{"1", "Сколько будет 2 + 2?"}
var Next = Lesson{"2", "Сложение десятков"}

type Attempt struct {
	Student string `json:"student"`
	Lesson  string `json:"lesson"`
	ID      string `json:"attempt"`
	Passed  bool   `json:"passed"`
	Final   bool   `json:"final"`
}
