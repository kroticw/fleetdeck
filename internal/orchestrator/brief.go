// Package orchestrator appoints the session a fleet is led from: it writes the
// orchestrator's working order where the session can read it, tells the
// session to read it, and pins the session to the panel's orchestrator column.
//
// A new session and an existing one are appointed the same way — the same
// file, the same one-line message, the same pin — and differ only in that a
// new one is started first. Two paths that loaded the knowledge differently
// would drift apart, and the difference would surface only as two
// orchestrators that behave differently.
//
// Why a file and a line rather than the working order as the message: a reply
// is submitted to the session's prompt, and a long, multi-line one can be left
// there as an unsent paste instead of starting a turn. The claude-agents
// fleet tooling found this and has to press Enter after such replies itself.
// One line has nothing to collapse, and the file stays on disk for the
// orchestrator to read again once its context has been compacted.
package orchestrator

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/kroticw/fleetdeck/docs"
)

// marker is the brief's first line. A file that does not start with it was not
// written by fleetdeck, and is never replaced.
const marker = "<!-- fleetdeck: the orchestrator's brief, written by the orchestrator wizard and rewritten each time it runs -->"

// briefName is the brief's file name inside the directory BriefPath picks.
const briefName = "orchestrator.md"

// ErrNotOurs is WriteBrief refusing a file fleetdeck did not write.
var ErrNotOurs = errors.New("not written by fleetdeck")

// ours is the one rule for "fleetdeck wrote this": the content starts with the
// marker. WriteBrief refuses by it and ReadBriefState reports by it, so the
// panel cannot call a file foreign that the wizard would replace, or ours one
// the wizard refuses.
func ours(content []byte) bool {
	return bytes.HasPrefix(content, []byte(marker))
}

// BriefState is what stands at a brief's path, as a session told to read it
// would find it.
type BriefState int

const (
	// BriefNone is nothing a session could read as a working order: no file,
	// something that is not a regular file, or a file that cannot be opened.
	BriefNone BriefState = iota
	// BriefOurs is a brief fleetdeck wrote.
	BriefOurs
	// BriefForeign is a readable file fleetdeck did not write: the one
	// WriteBrief refuses with ErrNotOurs, and the one a session pinned beside
	// it reads as its working order without anything telling it otherwise.
	BriefForeign
)

// ReadBriefState says what is at path. Only as many bytes as the marker has
// are read, so a large file costs no more than a small one.
//
// The path is looked at before it is opened: opening a named pipe that has no
// writer blocks, and a collect cycle must not stop on one.
func ReadBriefState(path string) BriefState {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return BriefNone
	}
	f, err := os.Open(path)
	if err != nil {
		return BriefNone
	}
	defer func() { _ = f.Close() }()
	head := make([]byte, len(marker))
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return BriefNone
	}
	if ours(head[:n]) {
		return BriefOurs
	}
	return BriefForeign
}

// Lang is the language the working order is given in: Russian for any "ru"
// tag, English for everything else — the two languages it is written in.
func Lang(tag string) string {
	tag = strings.ToLower(tag)
	if tag == "ru" || strings.HasPrefix(tag, "ru-") {
		return "ru"
	}
	return "en"
}

// Knowledge is the orchestrator's working order, docs/<lang>/orchestrator.md.
func Knowledge(lang string) ([]byte, error) {
	return fs.ReadFile(docs.Orchestrator, Lang(lang)+"/orchestrator.md")
}

// Paths are the places the orchestrator is told about: the panel's board, its
// documentation directories and its configuration file.
type Paths struct {
	// BriefFile isolates the dev wizard without changing the documentation it describes.
	BriefFile string
	Board     string
	Docs      []string
	Config    string
}

// BriefPath is where the brief is written: the first documentation directory,
// which the panel's documentation section shows, or the board when the panel
// has no documentation directory.
func BriefPath(p Paths) string {
	if p.BriefFile != "" {
		return p.BriefFile
	}
	if len(p.Docs) > 0 {
		return filepath.Join(p.Docs[0], briefName)
	}
	return filepath.Join(p.Board, briefName)
}

// Brief is the file an orchestrator reads: the marker, where this panel keeps
// its board, documentation and configuration, then the working order itself.
func Brief(lang string, p Paths) ([]byte, error) {
	knowledge, err := Knowledge(lang)
	if err != nil {
		return nil, err
	}
	w := words[Lang(lang)]
	quote := func(paths []string) string {
		q := make([]string, len(paths))
		for i, s := range paths {
			q[i] = "`" + s + "`"
		}
		return strings.Join(q, ", ")
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "%s\n\n> %s\n>\n", marker, w.written)
	board := fmt.Sprintf(w.board, "`"+p.Board+"`", "`"+filepath.Join(p.Board, "cards")+"`")
	if _, err := os.Stat(filepath.Join(p.Board, "README.md")); err == nil {
		board += fmt.Sprintf(w.boardRules, "`"+filepath.Join(p.Board, "README.md")+"`")
	}
	fmt.Fprintf(&b, "> - %s\n", board)
	if len(p.Docs) > 0 {
		fmt.Fprintf(&b, "> - %s\n", fmt.Sprintf(w.docs, quote(p.Docs)))
	}
	if p.Config != "" {
		fmt.Fprintf(&b, "> - %s\n", fmt.Sprintf(w.config, "`"+p.Config+"`"))
	}
	b.WriteString("\n")
	b.Write(knowledge)
	return b.Bytes(), nil
}

// Message is what the appointed session is sent: one line, the same whichever
// session is appointed.
func Message(lang, briefPath string) string {
	return fmt.Sprintf(words[Lang(lang)].message, "`"+briefPath+"`")
}

// StageByHand is what the session keeping a card is sent when the operator
// moves it, in lang: one line, naming both stages and whose write it was.
//
// It says nothing about what to do with it. What a card's stage means for the
// work is the agent's own order (the card-keeping skill), and a panel telling
// an agent how to read its board would be a second, quieter copy of that order.
// What the agent cannot know without this line is only that the stage on disk
// is no longer the one it wrote.
func StageByHand(lang, cardPath, from, to string) string {
	return fmt.Sprintf(words[Lang(lang)].stage, from, to, "`"+cardPath+"`")
}

// ReviewRound is what the session keeping a card is sent when the operator
// hands it a round of review, in lang. Like StageByHand it says where, not what
// to do: how to answer is the card-keeping skill's.
func ReviewRound(lang string, n int, commentsPath, repliesPath string) string {
	return fmt.Sprintf(words[Lang(lang)].review, n, "`"+commentsPath+"`", "`"+repliesPath+"`")
}

// CodexReviewRound is ReviewRound for a Codex session, which has no
// card-keeping skill to say how to answer (CodexTask). The validator is the
// board's: the round's files are in <board>/reviews/<card>.
func CodexReviewRound(lang string, n int, commentsPath, repliesPath string) string {
	validator := filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(repliesPath))), "scripts", "validate_review.py")
	return fmt.Sprintf(words[Lang(lang)].codexReview, n, "`"+commentsPath+"`", "`"+repliesPath+"`", "`"+validator+"`")
}

// WriteBrief puts content at path, replacing a brief fleetdeck wrote before
// and refusing anything else there. The directory must exist: it is one the
// configuration names, and making it is setup's business, not this one's.
//
// The file is written beside its place and renamed in, so a session reading it
// never sees half of it.
func WriteBrief(path string, content []byte) error {
	existing, err := os.ReadFile(path)
	switch {
	case err == nil:
		if !ours(existing) {
			return fmt.Errorf("%s is %w: move it aside or rename it, and the wizard will write its own", path, ErrNotOurs)
		}
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+briefName+".*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(content)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return nil
}

// words are the brief's head, the message and a new session's name, in each language the working
// order is written in, and the one line a worker session is sent with its card (Task).
var words = map[string]struct {
	written, board, boardRules, docs, config, message, sessionName, task, codexTask, stage, review, codexReview, workerName string
}{
	"en": {
		written:    "fleetdeck's orchestrator wizard wrote this file when it appointed this panel's orchestrator, and will write it again the next time it runs.",
		board:      "The board: %s, its cards in %s",
		boardRules: "; the board's own rules are in %s",
		docs:       "Documentation: %s",
		config:     "The panel's configuration: %s",
		message:    "fleetdeck: this session has been appointed the fleet's orchestrator. Read the whole of %s and work by it from now on. If you had a task of your own before this message, do not drop it silently: tell the operator where you stopped.",
		// What a new session is called in the daemon's list and the panel's.
		sessionName: "orchestrator",
		task:        "fleetdeck: this session is taking on the board card %s. Read the whole card and work by it, keeping it up to date by the card-keeping skill: it is what the operator sees instead of reading this session.",
		// task for a Codex session, with the card-keeping skill's rules in it (CodexTask).
		codexTask: "fleetdeck: this session is taking on the board card %s. Read the whole card and work by it: it is what the operator sees instead of reading this session. " +
			"Keep it this way. Re-read the card before every write and change only your fields: stage, progress, worktree and the section \"## Лог\"; never rewrite the file, never touch id or session. " +
			"Start with stage: active and progress: 10. Progress is only 10/20/40/60/80/100: 10 started, 20 working, 40 draft handed over, 60 iterating on comments, 80 nearly done. " +
			"Add to \"## Лог\" one dated line per finding or decision, and keep that heading as it is. " +
			"Stuck on something outside you, or on a permission nobody can give: stage: blocked, and the reason as the last line of the log. " +
			"Finished: stage: review, and the last log line says where the result is (branch, PR, document as a [[link]]) and what the operator must do. " +
			"stage: done and progress: 100 are the operator's acceptance, never yours, even after a merge or a release. " +
			"Do not commit the board.",
		// What the session keeping a card is told when the operator moves its stage (StageByHand).
		stage: "fleetdeck: the operator moved this card's stage from %s to %s by hand — that write is not yours. Re-read the card %s before you write anything into it again.",
		// What the session keeping a card is told when the operator sends it a round of review (ReviewRound).
		review: "fleetdeck: the operator sent review round %d of your branch: the comments are in %s. Answer in %s by the card-keeping skill's review section.",
		// review for a Codex session, with the skill's review section in it (CodexReviewRound).
		codexReview: "fleetdeck: the operator sent review round %[1]d of your branch: the comments are in %[2]s. " +
			"Read it, never write it; take the comments whose round is %[1]d — the anchor's text is the truth, positions are a hint. " +
			"Commit the fixes first, then answer in %[3]s: one section per comment, below the earlier ones, which you never edit — " +
			"a line \"## c3\" with the comment's id, then \"status: fixed\", \"declined\" or \"question\", an optional \"commit: <sha>\", a blank line and what was done or why not. " +
			"Then run python3 %[4]s %[3]s; it must say replies are valid. A question waits for the next round.",
		// What a worker session is called when its card has no number.
		workerName: "worker",
	},
	"ru": {
		written:     "Этот файл записал мастер fleetdeck, когда назначал оркестратора этой панели, и перепишет при следующем прохождении.",
		board:       "Доска: %s, карточки — в %s",
		boardRules:  "; правила самой доски — в %s",
		docs:        "Документация: %s",
		config:      "Настройки панели: %s",
		message:     "fleetdeck: эта сессия назначена оркестратором флота. Прочитай целиком файл %s и дальше работай по нему. Если до этого сообщения у тебя была своя задача, не бросай её молча: скажи оператору, в каком она состоянии.",
		sessionName: "оркестратор",
		task:        "fleetdeck: эта сессия берёт в работу карточку доски %s. Прочитай карточку целиком и работай по ней, ведя её по скилу card-keeping: оператор видит карточку вместо того, чтобы читать эту сессию.",
		codexTask: "fleetdeck: эта сессия берёт в работу карточку доски %s. Прочитай карточку целиком и работай по ней: оператор видит карточку вместо того, чтобы читать эту сессию. " +
			"Веди её так. Перед каждой записью перечитывай карточку и меняй только свои поля: stage, progress, worktree и раздел «## Лог»; файл целиком не переписывай, id и session не трогай. " +
			"Начни с stage: active и progress: 10. Прогресс только 10/20/40/60/80/100: 10 — запустился, 20 — работаю, 40 — черновик отдан, 60 — итерация по замечаниям, 80 — почти готово. " +
			"В «## Лог» дописывай снизу одну строку с датой на находку или решение; заголовок раздела не переименовывай. " +
			"Упёрся во внешнюю причину или в разрешение, которого некому дать: stage: blocked и причина последней строкой лога. " +
			"Закончил: stage: review, и последняя строка лога говорит, где результат (ветка, PR, документ ссылкой [[имя]]) и что нужно от оператора. " +
			"stage: done и progress: 100 — приёмка оператора, не твоя работа, даже после мёржа или выпуска. " +
			"Доску не коммить.",
		stage:  "fleetdeck: оператор вручную перевёл стадию этой карточки из %s в %s — это не твоя запись. Перечитай карточку %s, прежде чем снова в неё писать.",
		review: "fleetdeck: оператор прислал раунд ревью %d твоей ветки: замечания в %s. Ответь в %s по разделу о ревью в скиле card-keeping.",
		codexReview: "fleetdeck: оператор прислал раунд ревью %[1]d твоей ветки: замечания в %[2]s. " +
			"Читай, но никогда не пиши в него; бери замечания с round %[1]d — истина текст якоря, позиции подсказка. " +
			"Сначала закоммить исправления, потом ответь в %[3]s: на каждое замечание раздел ниже прежних, прежние не правь — " +
			"строка «## c3» с id замечания, затем «status: fixed», «declined» или «question», необязательная «commit: <sha>», пустая строка и что сделано или почему нет. " +
			"Затем прогони python3 %[4]s %[3]s — он должен ответить replies are valid. На question жди следующего раунда.",
		workerName: "исполнитель",
	},
}
