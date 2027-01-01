//go:build linux

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

const resourceStatusCacheTTL = 5 * time.Second

var ollamaStatusCache struct {
	mu      sync.Mutex
	value   string
	updated time.Time
}

// botResourceUsage reports coarse host resource percentages without exposing capacity or paths.
func (s *Server) botResourceUsage() string {
	resourceStatusCache.mu.Lock()
	defer resourceStatusCache.mu.Unlock()
	if time.Since(resourceStatusCache.updated) < resourceStatusCacheTTL && resourceStatusCache.value != "" {
		return resourceStatusCache.value
	}
	lines := []string{"Ressources :"}
	cpuPct, cpuOK := readCPUUsage()
	lines = append(lines, statusMetricLine("CPU", cpuPct, cpuOK, utilizationLevel(cpuPct)))
	if load, cpus, ok := readLoad(); ok && cpus > 0 {
		unit := "cœurs"
		if cpus == 1 {
			unit = "cœur"
		}
		lines = append(lines, fmt.Sprintf("Charge moyenne : %s (%.1f sur %d %s)", loadLevel(load, cpus), load, cpus, unit))
	}
	diskFree, diskTotal, diskOK := s.diskSpace()
	if diskOK {
		lines = append(lines, statusMetricLine("Disque", usedPercent(diskTotal-diskFree, diskTotal), true, capacityLevel(diskFree, diskTotal)))
	} else {
		lines = append(lines, statusMetricLine("Disque", 0, false, ""))
	}
	ramTotal, ramAvailable := readTotalRAM(), readAvailableRAM()
	if ramTotal > 0 && ramAvailable >= 0 {
		if ramAvailable > ramTotal {
			ramAvailable = ramTotal
		}
		lines = append(lines, statusMetricLine("RAM", usedPercent(ramTotal-ramAvailable, ramTotal), true, capacityLevel(ramAvailable, ramTotal)))
	} else {
		lines = append(lines, statusMetricLine("RAM", 0, false, ""))
	}
	lines = append(lines, gpuUsageLines()...)
	resourceStatusCache.value = strings.Join(lines, "\n")
	resourceStatusCache.updated = time.Now()
	return resourceStatusCache.value
}

// statusMetricLine formats a resource as a health level and its used percentage.
func statusMetricLine(label string, percent int, ok bool, level string) string {
	if !ok || percent < 0 || percent > 100 {
		return label + " : indisponible"
	}
	return fmt.Sprintf("%s : %s (%d %%)", label, level, percent)
}

// utilizationLevel classifies CPU or GPU use by percentage.
func utilizationLevel(percent int) string {
	if percent >= 95 {
		return "crit"
	}
	if percent >= 80 {
		return "warn"
	}
	return "ok"
}

// ollamaStatus groups connector health and remote model GPU-memory allocation.
func (s *Server) ollamaStatus() string {
	ollamaStatusCache.mu.Lock()
	defer ollamaStatusCache.mu.Unlock()
	if time.Since(ollamaStatusCache.updated) < resourceStatusCacheTTL && ollamaStatusCache.value != "" {
		return ollamaStatusCache.value
	}
	ollamaStatusCache.value = s.readOllamaStatus()
	ollamaStatusCache.updated = time.Now()
	return ollamaStatusCache.value
}

// readOllamaStatus builds the connector state and optional remote GPU-allocation detail.
// The endpoint may be a remote proxy or load-balancer: its GPU figures are
// reported by that service, not measured on the f2f host.
func (s *Server) readOllamaStatus() string {
	if s.ollama == nil || !s.ollama.Enabled() {
		return "Endpoint compatible Ollama : désactivé"
	}
	state := "disponible"
	if s.ollama.LastError() != "" {
		state = "en échec"
	} else if !s.ollama.Up() {
		state = "en attente de vérification"
	}
	lines := []string{"Endpoint compatible Ollama : " + state, "Modèle standard : " + s.ollama.Model}
	if s.ollamaExpert != nil && s.ollamaExpert.Enabled() {
		lines = append(lines, "Modèle expert : "+s.ollamaExpert.Model)
	}
	if n := s.ollama.LoadedContext(); n > 0 {
		lines = append(lines, fmt.Sprintf("Contexte standard : %d jetons", n))
	}
	if s.ollamaExpert != nil && s.ollamaExpert.Enabled() {
		if n := s.ollamaExpert.LoadedContext(); n > 0 {
			lines = append(lines, fmt.Sprintf("Contexte expert : %d jetons", n))
		}
	}
	if s.ollamaDecision != nil && s.ollamaDecision.Enabled() {
		lines = append(lines, "Modèle décisionnel : "+s.ollamaDecision.Model+" (évaluations encore sur le modèle standard)")
		if n := s.ollamaDecision.LoadedContext(); n > 0 {
			lines = append(lines, fmt.Sprintf("Contexte décisionnel : %d jetons", n))
		}
	}
	if s.ollamaTranscribe != nil && s.ollamaTranscribe.Enabled() {
		lines = append(lines, "Modèle audio : "+s.ollamaTranscribe.Model)
		if n := s.ollamaTranscribe.LoadedContext(); n > 0 {
			lines = append(lines, fmt.Sprintf("Contexte audio : %d jetons", n))
		}
	}
	if s.ollama.Up() {
		used, models, ok := s.ollama.LoadedGPUUsage(context.Background())
		detail := "indisponible"
		if ok {
			switch {
			case models == 0:
				detail = "aucun modèle chargé"
			case used == 0:
				detail = fmt.Sprintf("aucune allocation VRAM déclarée (%d modèle(s))", models)
			default:
				detail = fmt.Sprintf("%s alloués à %d modèle(s), selon l'endpoint compatible Ollama", formatRAM(used), models)
			}
		}
		lines = append(lines, "Mémoire GPU des modèles : "+detail)
	}
	return strings.Join(lines, "\n")
}

// diskSpace reports free and total bytes for the volume holding server data.
func (s *Server) diskSpace() (free, total int64, ok bool) {
	if s.dataDir == "" {
		return 0, 0, false
	}
	free, total, ok = readDisk(s.dataDir)
	if !ok || total <= 0 || free < 0 {
		return 0, 0, false
	}
	if free > total {
		free = total
	}
	return free, total, true
}

// usedPercent calculates a rounded percentage while avoiding integer multiplication overflow.
func usedPercent(used, total int64) int {
	if total <= 0 || used <= 0 {
		return 0
	}
	if used > total {
		used = total
	}
	return int(float64(used)/float64(total)*100 + 0.5)
}

// gpuUsageLines reads a bounded nvtop snapshot and formats VRAM health per local GPU.
func gpuUsageLines() []string {
	ctx, cancel := context.WithTimeout(context.Background(), 750*time.Millisecond)
	defer cancel()
	raw, _ := runInfoCommand(ctx, "nvtop", "-s")
	var devices []nvDevice
	if len(raw) == 0 || raw[0] != '[' || json.Unmarshal(raw, &devices) != nil || len(devices) == 0 {
		return []string{statusMetricLine("VRAM serveur", 0, false, "")}
	}
	lines := make([]string, 0, min(len(devices), 8))
	for i, device := range devices {
		if i >= 8 {
			lines = append(lines, "VRAM serveur : autres GPU omis")
			break
		}
		name := strings.Join(strings.Fields(device.Name), " ")
		if name == "" {
			name = fmt.Sprintf("GPU %d", i+1)
		}
		nameRunes := []rune(name)
		if len(nameRunes) > 48 {
			name = string(nameRunes[:48])
		}
		label := "VRAM serveur (" + name + ")"
		percent, ok := gpuMemoryPercent(device.Used, device.Total)
		lines = append(lines, statusMetricLine(label, percent, ok, utilizationLevel(percent)))
	}
	return lines
}

// gpuMemoryPercent derives VRAM occupancy only from absolute used and total byte counts.
func gpuMemoryPercent(used, total string) (int, bool) {
	u, uerr := strconv.ParseInt(strings.TrimSpace(used), 10, 64)
	t, terr := strconv.ParseInt(strings.TrimSpace(total), 10, 64)
	if uerr != nil || terr != nil || t <= 0 || u < 0 {
		return 0, false
	}
	if u > t {
		u = t
	}
	return int(float64(u)/float64(t)*100 + 0.5), true
}
