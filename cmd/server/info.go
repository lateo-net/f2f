//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	guides "f2f"
	"f2f/internal/markdown"
)

// infoWait is how long one host reading may run.
// A missing tool or a hung nvtop must not hold the bot reply open.
const infoWait = 3 * time.Second

// infoGap is the shortest delay between two /info readings for one peer.
// The client already sends one bot request at a time. This stops a modified
// client from keeping df or nvtop running.
const infoGap = 2 * time.Second

// infoMaxLines and infoMaxRunes bound a table before it is sent to the chat.
const (
	infoMaxLines = 40
	infoMaxRunes = 4096
)

// runInfoCommand starts a fixed host tool. Tests replace it.
// The arguments are chosen by this program, never by the message text.
var runInfoCommand = defaultRunInfoCommand

// botInfo answers /info. /info api is public: it repeats the protocol table
// and does not read the host. The other readings stay reserved to the
// community moderator: partitions name mount points, and the memory figures
// are exact.
func (s *Server) botInfo(cid, peerID, lower string) string {
	if guides.InfoAPICommand(lower) {
		return guides.InfoAPIReply(lower)
	}
	if !s.isCreator(cid, peerID) {
		return "Cette information est réservée au modérateur de la communauté."
	}
	fields := strings.Fields(lower)
	kind := ""
	if len(fields) == 2 && fields[0] == "/info" {
		kind = fields[1]
	}
	switch kind {
	case "part", "mem", "gpu", "load", "temp", "llm":
		if !s.allowInfo(peerID) {
			return "Réessaie dans un instant."
		}
	default:
		return infoUsage()
	}
	switch kind {
	case "part":
		return hostTable("df", "-hP")
	case "mem":
		return hostTable("free", "-h")
	case "gpu":
		return hostGPU()
	case "load":
		return infoLoad()
	case "temp":
		return infoTemp()
	case "llm":
		return s.infoLLM()
	default:
		return infoUsage()
	}
}

// infoUsage lists the readings as a table. Anything else, including extra words, stays here.
func infoUsage() string {
	return markdown.Table([]string{"Commande", "Description"}, [][]string{
		{"/info api", "Endpoints principaux"},
		{"/info part", "Partitions"},
		{"/info mem", "Mémoire"},
		{"/info gpu", "Cartes graphiques"},
		{"/info load", "Charge et durée de fonctionnement"},
		{"/info temp", "Températures des capteurs"},
		{"/info llm", "État, modèles configurés et modèle audio"},
	})
}

// infoLoad reports the three load averages and how long the machine has been up.
// A figure the operating system does not provide is said to be missing.
func infoLoad() string {
	one, five, fifteen, cpus, ok := readLoadDetail()
	rows := make([][]string, 0, 3)
	if !ok {
		rows = append(rows, []string{"Charge", "non exposée sur ce système"})
	} else {
		unit := "cœurs"
		if cpus == 1 {
			unit = "cœur"
		}
		rows = append(rows,
			[]string{"Charge (1, 5 et 15 min)", fmt.Sprintf("%.1f, %.1f, %.1f", one, five, fifteen)},
			[]string{"Processeurs", fmt.Sprintf("%d %s", cpus, unit)},
		)
	}
	if up, ok := readUptime(); ok {
		rows = append(rows, []string{"En service depuis", formatUptime(up)})
	}
	return markdown.Table([]string{"Indicateur", "Valeur"}, rows)
}

// formatUptime writes a duration in days, hours, and minutes.
func formatUptime(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	days := d / (24 * time.Hour)
	d -= days * 24 * time.Hour
	hours := d / time.Hour
	d -= hours * time.Hour
	mins := d / time.Minute
	switch {
	case days > 0:
		return fmt.Sprintf("%d j %d h %d min", days, hours, mins)
	case hours > 0:
		return fmt.Sprintf("%d h %d min", hours, mins)
	default:
		return fmt.Sprintf("%d min", mins)
	}
}

// infoTemp lists all temperature sensors exposed by the kernel.
func infoTemp() string {
	lines := readCPUTemps()
	if len(lines) == 0 {
		return "Aucune température n'est exposée."
	}
	return clipInfo(markdown.Table([]string{"Capteur", "Température"}, temperatureRows(lines)))
}

// infoLLM reports the connector state and administrator-configured model tags,
// including the audio model. It never exposes the inference endpoint URL or
// claims the decision model is active.
func (s *Server) infoLLM() string {
	rawStandardModel := "ministral-3:3b"
	if s.ollama != nil && strings.TrimSpace(s.ollama.Model) != "" {
		rawStandardModel = s.ollama.Model
	}
	standardModel := infoModelTag(rawStandardModel)

	state := "désactivé"
	if s.ollama != nil && s.ollama.Enabled() {
		switch {
		case s.ollama.LastError() != "":
			if s.ollama.LastError() == "configured model is not installed" {
				state = "modèle absent"
			} else {
				state = "en échec"
			}
		case s.ollama.Up():
			state = "opérationnel"
		default:
			state = "pas encore joignable"
		}
	}

	expert := strings.TrimSpace(s.ollamaExpertModel)
	expertValue := "non configuré"
	if expert != "" {
		expertValue = infoModelTag(expert)
		switch {
		case expert == strings.TrimSpace(rawStandardModel):
			expertValue += " (identique au standard, choix expert désactivé)"
		case s.ollama == nil || !s.ollama.Enabled():
			expertValue += " (endpoint LLM désactivé)"
		case s.ollamaExpert == nil || !s.ollamaExpert.Enabled():
			expertValue += " (non activé)"
		case s.ollamaExpert.LastError() != "":
			expertValue += " (modèle indisponible)"
		case s.ollamaExpert.Up():
			expertValue += " (opérationnel)"
		default:
			expertValue += " (disponibilité non vérifiée)"
		}
	}

	decision := strings.TrimSpace(s.ollamaDecisionModel)
	decisionValue := "non configuré (prévu)"
	if decision != "" {
		decisionValue = infoModelTag(decision)
		switch {
		case s.ollama == nil || !s.ollama.Enabled():
			decisionValue += " (endpoint LLM désactivé)"
		case s.ollamaDecision == nil || !s.ollamaDecision.Enabled():
			decisionValue += " (chargement prévu, évaluations encore sur le modèle standard)"
		case s.ollamaDecision.LoadedContext() > 0:
			decisionValue += " (chargé, évaluations encore sur le modèle standard)"
		default:
			decisionValue += " (chargement prévu, évaluations encore sur le modèle standard)"
		}
	}

	return markdown.Table([]string{"Indicateur", "Valeur"}, [][]string{
		{"Service LLM", state},
		{"Modèle standard", standardModel},
		{"Modèle expert", expertValue},
		{"Modèle décisionnel", decisionValue},
		{"Modèle audio", s.infoAudioModel()},
	})
}

// infoAudioModel reports the configured speech-model tag for the moderator.
// An empty tag means transcription is off. The endpoint URL stays hidden.
func (s *Server) infoAudioModel() string {
	if s.transcribeDisabled {
		return "désactivé par l'administrateur"
	}
	model := strings.TrimSpace(s.ollamaTranscribeModel)
	if model == "" && s.ollamaTranscribe != nil {
		model = strings.TrimSpace(s.ollamaTranscribe.Model)
	}
	if model == "" {
		return "désactivé"
	}
	value := infoModelTag(model)
	if !s.voiceTranscribeEnabled() {
		value += " (endpoint LLM désactivé)"
	} else if n := s.ollamaTranscribe.LoadedContext(); n > 0 {
		value += fmt.Sprintf(" (chargé, %d jetons)", n)
	}
	return value
}

// infoModelTag collapses line breaks and bounds an administrator-configured tag
// before displaying it in a chat reply.
func infoModelTag(tag string) string {
	tag = strings.Join(strings.Fields(tag), " ")
	if tag == "" {
		return "non configuré"
	}
	runes := []rune(tag)
	if len(runes) > 128 {
		return string(runes[:128]) + "…"
	}
	return tag
}

// allowInfo reports whether this peer may start another reading.
// The same peer is accepted again after infoGap.
func (s *Server) allowInfo(peer string) bool {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if next, ok := s.infoNext[peer]; ok {
		if now.Before(next) {
			return false
		}
		// An existing peer keeps its deadline state even when the map is full.
		s.infoNext[peer] = now.Add(infoGap)
		return true
	}
	if s.infoNext == nil {
		s.infoNext = map[string]time.Time{}
	}
	for id, at := range s.infoNext {
		if !at.After(now) {
			delete(s.infoNext, id)
		}
	}
	if len(s.infoNext) >= maxInfoNextEntries {
		return false
	}
	s.infoNext[peer] = now.Add(infoGap)
	return true
}

// hostTable runs one fixed command and returns a clipped Markdown table.
// A missing program or an empty failure does not include the raw error.
func hostTable(name string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), infoWait)
	defer cancel()
	out, err := runInfoCommand(ctx, name, args...)
	text := strings.TrimSpace(string(out))
	if text == "" {
		if errors.Is(err, exec.ErrNotFound) {
			return name + " n'est pas installé sur le serveur."
		}
		return name + " n'a pas répondu."
	}
	return clipInfo(hostOutputTable(name, text))
}

// hostGPU tries the available GPU tools, then falls back to kernel information.
// Process command lines and raw tool errors are never included in the reply.
func hostGPU() string {
	return gpuStatus()
}

// defaultRunInfoCommand runs name and keeps at most 24 KiB of its standard output.
func defaultRunInfoCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var buf bytes.Buffer
	cmd.Stdout = &limitedBuffer{buf: &buf, left: 24 << 10}
	cmd.Stderr = io.Discard
	err := cmd.Run()
	if buf.Len() == 0 {
		return nil, err
	}
	return buf.Bytes(), nil
}

// limitedBuffer stops writing once left reaches zero.
type limitedBuffer struct {
	buf  *bytes.Buffer
	left int
}

// Write keeps the first bytes and discards the rest.
func (l *limitedBuffer) Write(p []byte) (int, error) {
	if l.left > 0 {
		take := p
		if len(take) > l.left {
			take = take[:l.left]
		}
		n, err := l.buf.Write(take)
		l.left -= n
		if err != nil {
			return n, err
		}
	}
	return len(p), nil
}

// clipInfo keeps the first lines and the first runes of a host reading.
func clipInfo(text string) string {
	lines := strings.Split(text, "\n")
	cut := false
	if len(lines) > infoMaxLines {
		lines = lines[:infoMaxLines]
		cut = true
	}
	text = strings.TrimSpace(strings.Join(lines, "\n"))
	if utf8.RuneCountInString(text) > infoMaxRunes {
		text = string([]rune(text)[:infoMaxRunes])
		cut = true
	}
	if cut {
		text += "\n… (sortie tronquée)"
	}
	return text
}

// nvDevice is the part of an nvtop snapshot this reply keeps.
type nvDevice struct {
	Name    string `json:"device_name"`
	Arch    string `json:"device_architecture"`
	Temp    string `json:"temp"`
	Fan     string `json:"fan_speed"`
	Power   string `json:"power_draw"`
	Util    string `json:"gpu_util"`
	MemUtil string `json:"mem_util"`
	Total   string `json:"mem_total"`
	Used    string `json:"mem_used"`
	Procs   []struct {
		Cmd string `json:"cmdline"`
	} `json:"processes"`
}

// formatGPUSnapshot turns an nvtop JSON snapshot into a short reading.
// ok is false when the text is not a JSON array. Command arguments are omitted.
func formatGPUSnapshot(raw []byte) (string, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '[' {
		return "", false
	}
	var devices []nvDevice
	if json.Unmarshal(raw, &devices) != nil {
		return "", false
	}
	if len(devices) == 0 {
		return "Aucun GPU repéré.", true
	}
	rows := make([][]string, 0, len(devices))
	for _, d := range devices {
		name := strings.TrimSpace(d.Name)
		if name == "" {
			name = "GPU"
		}
		if arch := strings.TrimSpace(d.Arch); arch != "" {
			name += " (" + arch + ")"
		}
		rows = append(rows, []string{
			name,
			blank(d.Temp),
			blank(d.Fan),
			blank(d.Power),
			blank(d.Util),
			gpuMemory(d.Used, d.Total, d.MemUtil),
			programNames(d.Procs),
		})
	}
	return markdown.Table(
		[]string{"Appareil", "Température", "Ventilateur", "Puissance", "GPU", "Mémoire", "Processus"},
		rows,
	), true
}

// blank replaces an empty tool field with a dash.
func blank(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || s == "null" {
		return "—"
	}
	return s
}

// gpuMemory renders used and total bytes when nvtop sent them as decimal strings.
func gpuMemory(used, total, util string) string {
	u, uerr := strconv.ParseInt(strings.TrimSpace(used), 10, 64)
	t, terr := strconv.ParseInt(strings.TrimSpace(total), 10, 64)
	if uerr == nil && terr == nil && t > 0 {
		return formatRAM(u) + " / " + formatRAM(t)
	}
	util = strings.TrimSpace(util)
	if util == "" {
		return "—"
	}
	return util
}

// programNames lists up to eight program names, without their arguments.
func programNames(procs []struct {
	Cmd string `json:"cmdline"`
}) string {
	if len(procs) == 0 {
		return ""
	}
	var names []string
	extra := 0
	for _, p := range procs {
		name := programBase(p.Cmd)
		if name == "" {
			continue
		}
		if len(names) == 8 {
			extra++
			continue
		}
		names = append(names, name)
	}
	if len(names) == 0 {
		return ""
	}
	text := strings.Join(names, ", ")
	if extra > 0 {
		text += fmt.Sprintf(", et %d autres", extra)
	}
	return text
}

// programBase is the file name of the first token of a process command line.
func programBase(cmdline string) string {
	cmdline = strings.TrimSpace(cmdline)
	if cmdline == "" {
		return ""
	}
	field := cmdline
	if i := strings.IndexAny(cmdline, " \t"); i >= 0 {
		field = cmdline[:i]
	}
	base := filepath.Base(field)
	if base == "." || base == string(filepath.Separator) {
		return ""
	}
	return base
}
