package webapp

import (
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

type blob struct {
	SHA  string `json:"sha256"`
	Size int64  `json:"size"`
}
type entry struct {
	Path    string `json:"path"`
	Kind    string `json:"kind"`
	Version int    `json:"version"`
	Date    string `json:"date"`
	Text    string `json:"text,omitempty"`
	Blob    *blob  `json:"blob,omitempty"`
	Deleted bool   `json:"deleted,omitempty"`
}
type operation struct {
	ID      string `json:"op_id"`
	Seq     int    `json:"server_sequence,omitempty"`
	Kind    string `json:"entity_type"`
	Entity  string `json:"entity_id"`
	Action  string `json:"op_type"`
	Payload string `json:"payload_json"`
	Date    string `json:"created_at"`
}
type vault struct {
	sync.Mutex
	seq    int
	files  map[string]entry
	hidden map[string]map[string]entry
}

func newVault() *vault {
	return &vault{files: map[string]entry{}, hidden: map[string]map[string]entry{}}
}

func valid(p string) bool {
	if len(p) > 2048 || strings.ContainsAny(p, "\\:*?\"<>|") || strings.IndexFunc(p, unicode.IsControl) >= 0 {
		return false
	}
	for _, part := range strings.Split(p, "/") {
		if part == "" || len(part) > 240 || strings.HasPrefix(part, ".") || strings.TrimSpace(part) != part || strings.HasSuffix(part, ".") || strings.HasSuffix(part, "~") || strings.HasSuffix(part, ".tmp") || strings.HasSuffix(part, ".swp") {
			return false
		}
	}
	return true
}
func under(p, root string) bool { return root == "" || p == root || strings.HasPrefix(p, root+"/") }

// Replay folder and Deal lifecycle operations as subtree changes. Plugin
// records have their own schema and are never exposed to Web or MCP.
func (v *vault) apply(o operation) error {
	switch o.Kind {
	case "workspace", "workspace-folder", "folder", "file":
	default:
		return nil
	}
	var d struct {
		Path, PreviousPath, FromPath, ToPath, Content string
		Blob                                          *blob
		DataBase64                                    *string
	}
	if o.Payload != "" && json.Unmarshal([]byte(o.Payload), &d) != nil {
		return fmt.Errorf("повреждена операция %d", o.Seq)
	}
	p := cmp.Or(d.Path, o.Entity)
	if !valid(p) {
		return nil
	}
	switch o.Action {
	case "create", "update":
		if d.DataBase64 != nil {
			return fmt.Errorf("старый формат файла %s", p)
		}
		v.files[p] = entry{Path: p, Kind: o.Kind, Version: o.Seq, Date: o.Date, Text: d.Content, Blob: d.Blob}
	case "move", "rename", "delete", "trash":
		from := cmp.Or(d.FromPath, d.PreviousPath, p)
		to := cmp.Or(d.ToPath, p)
		if !valid(from) || !valid(to) {
			return nil
		}
		group := map[string]entry{}
		for k, e := range v.files {
			if !under(k, from) {
				continue
			}
			delete(v.files, k)
			e.Version = o.Seq
			e.Date = o.Date
			group[strings.TrimPrefix(k, from)] = e
		}
		switch o.Action {
		case "trash":
			v.hidden[o.Entity] = group
		case "delete":
			if e, ok := group[""]; ok && o.Kind == "file" {
				e.Deleted = true
				v.files[p] = e
			}
		default:
			for suffix, e := range group {
				e.Path = to + suffix
				v.files[e.Path] = e
			}
		}
	case "restore":
		for suffix, e := range v.hidden[o.Entity] {
			e.Path = p + suffix
			e.Version = o.Seq
			v.files[e.Path] = e
		}
		delete(v.hidden, o.Entity)
	case "hard-delete":
		delete(v.hidden, o.Entity)
	}
	return nil
}

func (c client) refresh(v *vault) error {
	for {
		var page struct {
			Ops  []operation
			More bool `json:"has_more"`
		}
		if err := c.post("/api/v1/sync/pull", dict{"since_sequence": v.seq, "page_limit": 100}, &page); err != nil {
			return err
		}
		for _, o := range page.Ops {
			if o.Seq <= v.seq {
				return fmt.Errorf("неверный порядок операций")
			}
			if err := v.apply(o); err != nil {
				return err
			}
			v.seq = o.Seq
		}
		if !page.More {
			return nil
		}
		if len(page.Ops) == 0 {
			return fmt.Errorf("неполная история")
		}
	}
}

func (v *vault) list(prefix, q string, trash bool) []entry {
	out := []entry{}
	q = strings.ToLower(strings.TrimSpace(q))
	for _, e := range v.files {
		if e.Deleted != trash || !under(e.Path, prefix) {
			continue
		}
		body := e.Text
		start := 0
		if q != "" && !strings.Contains(strings.ToLower(e.Path), q) {
			lower := strings.ToLower(body)
			i := strings.Index(lower, q)
			if i < 0 {
				continue
			}
			start = max(0, utf8.RuneCountInString(lower[:i])-42)
		}
		for start > 0 {
			_, n := utf8.DecodeRuneInString(body)
			body = body[n:]
			start--
		}
		end := 0
		for n := 0; n < 160 && end < len(body); n++ {
			_, width := utf8.DecodeRuneInString(body[end:])
			end += width
		}
		e.Text = body[:end]
		out = append(out, e)
	}
	slices.SortFunc(out, func(a, b entry) int { return cmp.Or(cmp.Compare(b.Version, a.Version), cmp.Compare(a.Path, b.Path)) })
	return out
}

type change struct {
	Action  string `json:"action"`
	Path    string `json:"path"`
	To      string `json:"to,omitempty"`
	Version int    `json:"version,omitempty"`
	Text    string `json:"text,omitempty"`
	Blob    *blob  `json:"-"`
}

func op(kind, id, action string, data dict) operation {
	raw, _ := json.Marshal(data)
	return operation{ID: rand.Text(), Kind: kind, Entity: id, Action: action, Payload: string(raw), Date: time.Now().UTC().Format(time.RFC3339Nano)}
}
func (v *vault) free(p string) bool {
	if !valid(p) {
		return false
	}
	for k, e := range v.files {
		if !e.Deleted && strings.EqualFold(k, p) {
			return false
		}
	}
	if parent := path.Dir(p); parent != "." {
		e, ok := v.files[parent]
		return ok && !e.Deleted && e.Kind != "file"
	}
	return true
}
func (v *vault) plan(x change) ([]operation, error) {
	p := x.Path
	if !valid(p) {
		return nil, fmt.Errorf("недопустимый путь")
	}
	e, exists := v.files[p]
	data := dict{"path": p}
	switch x.Action {
	case "project", "folder", "create":
		if !v.free(p) {
			return nil, problem{409, "Имя занято или родительская папка отсутствует"}
		}
		if x.Action == "project" {
			if strings.Contains(p, "/") {
				return nil, fmt.Errorf("укажите название проекта без /")
			}
			id := uuid.NewString()
			data["workspaceId"] = id
			data["name"] = p
			data["metadata"] = dict{"schemaVersion": 2, "workspaceId": id, "workspaceName": p, "workspaceTools": []string{"verstak.notes", "verstak.files", "verstak.projects"}}
			return []operation{op("workspace", id, "create", data), op("folder", p+"/Notes", "create", dict{"path": p + "/Notes"})}, nil
		}
		if x.Action == "folder" {
			return []operation{op("folder", p, "create", data)}, nil
		}
	case "update", "delete", "move", "restore":
		if !exists || e.Kind != "file" || e.Version != x.Version || e.Deleted != (x.Action == "restore") {
			return nil, problem{409, "Версия изменилась. Сохраните копию или откройте актуальный файл."}
		}
		switch x.Action {
		case "move":
			if !v.free(x.To) {
				return nil, problem{409, "Недоступный путь назначения"}
			}
			data = dict{"fromPath": p, "toPath": x.To}
		case "restore":
			if !v.free(p) {
				return nil, problem{409, "Сначала восстановите папку"}
			}
			x.Action = "create"
			x.Text = e.Text
			x.Blob = e.Blob
		case "update":
			if e.Blob != nil {
				return nil, fmt.Errorf("вложение нельзя перезаписать")
			}
		}
	default:
		return nil, fmt.Errorf("неизвестное действие")
	}
	if x.Action == "create" || x.Action == "update" {
		if x.Blob != nil {
			data["blob"] = x.Blob
			data["contentHash"] = x.Blob.SHA
		} else {
			if !utf8.ValidString(x.Text) || strings.ContainsRune(x.Text, 0) {
				return nil, fmt.Errorf("ожидается текст UTF-8")
			}
			data["content"] = x.Text
			data["contentHash"] = fmt.Sprintf("%x", sha256.Sum256([]byte(x.Text)))
		}
	}
	return []operation{op("file", p, x.Action, data)}, nil
}
func (c client) write(v *vault, x change) (entry, error) {
	ops, err := v.plan(x)
	if err != nil {
		return entry{}, err
	}
	var result struct {
		Count    int
		Sequence int `json:"accepted_sequence"`
	}
	err = c.post("/api/v1/sync/push", dict{"expected_sequence": v.seq, "idempotency_key": rand.Text(), "device_id": c.Device, "ops": ops}, &result)
	if err != nil {
		return entry{}, err
	}
	if result.Count != len(ops) {
		return entry{}, fmt.Errorf("сервер не принял изменения")
	}
	if err = c.refresh(v); err != nil {
		return entry{}, err
	}
	p := x.Path
	if x.Action == "move" {
		p = x.To
	}
	e := v.files[p]
	if e.Version > result.Sequence || e.Version == 0 {
		return entry{}, problem{409, "Файл снова изменился. Обновите список."}
	}
	return e, nil
}
