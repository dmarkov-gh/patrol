package contract

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// Asks with their commands inline: a nushell list, then lines after a cd.
const (
	askList = "Сохрани дерево окон: step-сессии `cmux get` запрещён. Выполни из каталога " +
		"`/repo/demo` (nushell) и не закрывай окно до конца:\n\n" +
		"[(do { sleep 10sec; cmux sidebar open patrol-demo }) (scripts/patrol cmux get identify) " +
		"(scripts/patrol cmux get rpc pane.list) (scripts/patrol cmux get list-workspaces) (scripts/patrol cmux get tree) " +
		"(scripts/patrol cmux get tree --workspace $env.CMUX_WORKSPACE_ID)] | str join (char nl) | save -f " +
		"_work/issues/tree.txt\n\nПотом закрой окно и ответь done. При ошибке " +
		"пришли вывод."
	askLines = "Сделай пробный запуск claude (nushell), каталог /repo/demo. " +
		"Хватит одного раза.\n\ncd /repo/demo\n" +
		"let files = ([README.md docs/a.md docs/b.md] | each {|f| $f | path expand --no-symlink})\n" +
		"$files | each {|f| open --raw $f} | str join (char nl) | save -f /tmp/all.md\n" +
		"claude -p --agent lead --model sonnet --settings $settings --output-format stream-json \"Say ok.\" | " +
		"save -f _work/issues/probe.jsonl\n\n" +
		"Всё хорошо, если в файле есть `result` и нет " +
		"`error`. Тогда ответь done."
)

func TestCommandText(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name        string
		text        string
		inline      []string // a prefix of each inline command found, in order
		question    bool     // CheckQuestion passes
		ask         bool     // CheckAskText passes
		fencedShell int
	}{
		{name: "a nushell list", text: askList, inline: []string{"[(do { sleep 10sec"}},
		{name: "lines after a cd", text: askLines, inline: []string{"cd /repo/demo", "let files", "claude -p"}},
		{
			name: "plain Russian with identifiers, paths and slash commands",
			text: "Проверь `command` и `dir` в `app/internal/area/ask.go`, затем вызови `/research #12`. " +
				"Файл `_work/issues/tree.txt` уже есть, `git` стоит, а make — это цель сборки.\n- пункт с `StepAsk.Text`",
			question: true, ask: true,
		},
		{name: "a bare program in a span", text: "Нужен `cmux` и `claude`.", question: true, ask: true},
		{
			name:     "a shell block starting with cd",
			text:     "Запусти:\n\n```nu\ncd /repo/patrol\nscripts/patrol cmux get tree\n```\n\nи ответь done.",
			question: true, fencedShell: 1,
		},
		{
			name:        "a shell block without cd, inside a list item",
			text:        "- шаг первый:\n  ```sh\n  scripts/patrol cmux get tree\n  ```",
			fencedShell: 1, ask: false,
		},
		{
			name:     "comment lines before cd",
			text:     "Запусти:\n\n```nu\n# снимок дерева\n\ncd /repo/patrol\nscripts/patrol cmux get tree\n```",
			question: true, fencedShell: 1,
		},
		{
			name:     "an untagged block of tool output",
			text:     "Вывод:\n\n```\n$ git status --short\nM  app/internal/area/ask.go\nrm -rf /tmp/x: done\n```",
			question: true, ask: true,
		},
		{name: "span git diff", text: "Посмотри `git diff` по ветке.", question: true, ask: true},
		{name: "span make app-test", text: "Цель `make app-test` упала.", question: true, ask: true},
		{name: "span go test", text: "Шаг `go test` прошёл.", question: true, ask: true},
		{name: "span export default", text: "В модуле нет `export default`.", question: true, ask: true},
		{name: "span env var", text: "Задай `env var` в config.", question: true, ask: true},
		{name: "span open question", text: "Остался `open question`.", question: true, ask: true},
		{name: "span cmux get", text: "Step-сессии `cmux get` запрещён.", question: true, ask: true},
		{name: "span scripts/patrol propose", text: "Шаг вызвал `scripts/patrol propose` и ждёт.", question: true, ask: true},
		{
			name: "a patrol call inside a Russian sentence", text: "Запусти scripts/patrol cmux get tree и пришли вывод",
			inline: []string{"Запусти scripts/patrol"},
		},
		{
			name: "a patrol call with a redirect before prose",
			text: "scripts/patrol cmux get tree > _work/issues/x.txt — и пришли вывод", inline: []string{"scripts/patrol"},
		},
		{name: "plain scripts/patrol propose", text: "Вызови scripts/patrol propose и жди.", question: true, ask: true},
		{name: "a span with a flag", text: "Запусти `git diff --stat` и пришли вывод.", question: true, ask: true},
		{
			name: "a span calling patrol", text: "Запусти `scripts/patrol cmux get tree`.", inline: []string{"scripts/patrol"},
			question: true,
		},
		{name: "span glab api --paginate", text: "Шаг звал `glab api --paginate` и упал.", question: true, ask: true},
		{name: "span git -C", text: "Смотри `git -C /repo log` в отчёте.", question: true, ask: true},
		{name: "span go test ./...", text: "Прошёл `go test ./...` целиком.", question: true, ask: true},
		{
			name: "a span quoting a Postgres error", text: "Ошибка: `LINE 1: SELECT state FROM pictures`.",
			question: true, ask: true,
		},
		{name: "list item git worktree", text: "- git worktree грязный", question: true, ask: true},
		{name: "list item docker image", text: "- docker image не собрался", question: true, ask: true},
		{name: "list item npm audit", text: "- npm audit нашёл 3", question: true, ask: true},
		{name: "list item open questions", text: "- open questions (two)", question: true, ask: true},
		{name: "a lone hyphen in Russian", text: "git - система контроля версий", question: true, ask: true},
		{name: "a lone hyphen in English", text: "git - the version control system", question: true, ask: true},
		{name: "a plain-line command", text: "Запусти:\n\ngit -C /repo log", inline: []string{"git -C"}},
		{
			name: "a nu block without cd opening with a bracketed call",
			text: "Запусти:\n\n```nu\n[(scripts/patrol cmux get identify) (scripts/patrol cmux get tree)] | str join (char nl) | " +
				"save -f _work/issues/cmux-227.txt\n```",
			fencedShell: 1,
		},
		{
			name: "a console block", text: "Так:\n\n```console\n$ git status\nnothing to commit\n```",
			question: true, fencedShell: 1,
		},
		{
			name: "a script body", text: "Скрипт:\n\n```sh\nset -euo pipefail\ngit fetch origin\n```",
			question: true, fencedShell: 1,
		},
		{
			name: "output after a prompt line", text: "Вывод:\n\n```sh\n$ go test ./...\nok  patrol/internal/area 0.4s\n```",
			question: true, fencedShell: 1,
		},
		{
			name:     "a quoted SQLite error in a span",
			text:     "Шаг упал: `sqlite: select id from item where state = ?: no such column: state`.",
			question: true, ask: true,
		},
		{name: "inline SQL", text: "Выполни SELECT id FROM item WHERE state = 'landed' на stage.", inline: []string{"SELECT id"}},
		{name: "SQL in a span", text: "Запрос `SELECT id FROM item` вернул пусто.", question: true, ask: true},
		{name: "fenced SQL", text: "Запрос:\n\n```sql\nSELECT id FROM item;\n```", question: true, ask: true},
		{name: "a slash command block", text: "Запусти в чате:\n\n```\n/research #12\n```", question: true, ask: true},
	} {
		got, fences := scan(c.text)
		if len(got) != len(c.inline) {
			t.Errorf("%s: inline %+v, want %d starting %q", c.name, got, len(c.inline), c.inline)
		} else {
			for k := range got {
				if !strings.HasPrefix(got[k].text, c.inline[k]) {
					t.Errorf("%s: inline %d is %q, want it to start %q", c.name, k, got[k].text, c.inline[k])
				}
			}
		}

		shell := slices.DeleteFunc(fences, func(f fence) bool { return !f.Shell })
		if len(shell) != c.fencedShell {
			t.Errorf("%s: %d shell blocks, want %d", c.name, len(shell), c.fencedShell)
		}

		if err := CheckQuestion(c.text); (err == nil) != c.question || err != nil && !errors.Is(err, ErrCommandText) {
			t.Errorf("%s: CheckQuestion %v, want ok %v", c.name, err, c.question)
		}

		err := CheckAskText(c.text)
		if (err == nil) != c.ask {
			t.Errorf("%s: CheckAskText %v, want ok %v", c.name, err, c.ask)
		}

		fields := err != nil && strings.Contains(err.Error(), "`command`") && strings.Contains(err.Error(), "`dir`")
		if want := !c.ask && !strings.Contains(c.name, "SQL"); fields != want {
			t.Errorf("%s: CheckAskText %v, want it to name the command and dir fields", c.name, err)
		}
	}
}
