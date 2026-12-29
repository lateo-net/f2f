// publish-forgejo-release uploads a signed release directory to ForgeJo.
//
//	go run ./scripts/forgejo-release -tag unstable -prerelease -replace -dir builds/release-unstable
//
// The workflow token stays in FORGEJO_TOKEN or GITHUB_TOKEN. The API address
// comes from FORGEJO_API_URL, or from GITHUB_SERVER_URL.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxReleaseFiles = 32
	maxReleaseFile  = 64 << 20
	maxTagRunes     = 80
	apiTimeout      = 16 * time.Second
	uploadTimeout   = 128 * time.Second
	maxAPIBody      = 64 << 10
)

// main publishes the directory, replacing only the unstable release.
func main() {
	tag := flag.String("tag", "", "release tag")
	dir := flag.String("dir", "", "directory of files to attach")
	title := flag.String("title", "", "release title; default is the tag")
	notes := flag.String("notes", "", "release notes")
	prerelease := flag.Bool("prerelease", false, "mark the release as a prerelease")
	replace := flag.Bool("replace", false, "replace the existing unstable release")
	flag.Parse()
	if err := publish(*tag, *dir, *title, *notes, *prerelease, *replace); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// publish checks the inputs, then creates or replaces the ForgeJo release.
func publish(tag, dir, title, notes string, prerelease, replace bool) error {
	if !validTag(tag) {
		return fmt.Errorf("étiquette de release refusée")
	}
	if replace && tag != "unstable" {
		return fmt.Errorf("seul unstable peut être remplacé")
	}
	if prerelease && tag != "unstable" {
		return fmt.Errorf("seul unstable est une préversion")
	}
	if title == "" {
		title = tag
	}
	files, err := releaseFiles(dir)
	if err != nil {
		return err
	}
	api, err := forgejoAPI()
	if err != nil {
		return err
	}
	token, err := forgejoToken()
	if err != nil {
		return err
	}
	repo, err := forgejoRepo()
	if err != nil {
		return err
	}
	client := forgejoClient()
	existing, err := getReleaseByTag(client, api, token, repo, tag)
	if err != nil {
		return err
	}
	if existing != 0 {
		if !replace {
			return fmt.Errorf("la release %s existe déjà", tag)
		}
		if err := deleteReleaseByTag(client, api, token, repo, tag); err != nil {
			return err
		}
		if err := deleteTag(client, api, token, repo, tag); err != nil {
			return err
		}
	} else if replace {
		// A leftover tag would keep the old commit after the release is gone.
		_ = deleteTag(client, api, token, repo, tag)
	}
	id, err := createRelease(client, api, token, repo, tag, title, notes, prerelease, os.Getenv("GITHUB_SHA"))
	if err != nil {
		return err
	}
	for _, path := range files {
		if err := uploadAsset(client, api, token, repo, id, path); err != nil {
			return err
		}
	}
	fmt.Println(tag)
	return nil
}

// validTag accepts the unstable name and the same simple names as a branch.
func validTag(tag string) bool {
	if tag == "" || utf8.RuneCountInString(tag) > maxTagRunes {
		return false
	}
	if strings.Contains(tag, "..") || strings.HasPrefix(tag, "/") || strings.HasSuffix(tag, "/") {
		return false
	}
	for _, part := range strings.Split(tag, "/") {
		if part == "" || strings.HasPrefix(part, "-") {
			return false
		}
		for _, r := range part {
			switch {
			case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			default:
				return false
			}
		}
	}
	return true
}

// releaseFiles lists the regular files to attach. The signed manifest is required.
func releaseFiles(dir string) ([]string, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, fmt.Errorf("dossier de release manquant")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var files []string
	haveManifest, haveSig := false, false
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if name == "." || name == ".." || strings.Contains(name, "/") || strings.Contains(name, "\\") {
			return nil, fmt.Errorf("nom de fichier refusé")
		}
		info, err := entry.Info()
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("fichier de release refusé")
		}
		if info.Size() <= 0 || info.Size() > maxReleaseFile {
			return nil, fmt.Errorf("taille de fichier refusée")
		}
		if name == "manifest.json" {
			haveManifest = true
		}
		if name == "manifest.json.sig" {
			haveSig = true
		}
		files = append(files, filepath.Join(dir, name))
		if len(files) > maxReleaseFiles {
			return nil, fmt.Errorf("trop de fichiers de release")
		}
	}
	if !haveManifest || !haveSig {
		return nil, fmt.Errorf("manifeste signé manquant")
	}
	return files, nil
}

// forgejoAPI returns the instance API root.
func forgejoAPI() (string, error) {
	if raw := strings.TrimSpace(os.Getenv("FORGEJO_API_URL")); raw != "" {
		return strings.TrimRight(raw, "/"), nil
	}
	server := strings.TrimRight(strings.TrimSpace(os.Getenv("GITHUB_SERVER_URL")), "/")
	if server == "" {
		server = strings.TrimRight(strings.TrimSpace(os.Getenv("FORGEJO_SERVER_URL")), "/")
	}
	if server == "" {
		return "", fmt.Errorf("adresse de l'API ForgeJo manquante")
	}
	return server + "/api/v1", nil
}

// forgejoToken reads the workflow token. The value is never printed.
func forgejoToken() (string, error) {
	for _, key := range []string{"FORGEJO_TOKEN", "GITHUB_TOKEN"} {
		if token := strings.TrimSpace(os.Getenv(key)); token != "" {
			return token, nil
		}
	}
	return "", fmt.Errorf("jeton ForgeJo manquant")
}

// forgejoRepo returns owner/repo for the current workflow repository.
func forgejoRepo() (string, error) {
	repo := strings.TrimSpace(os.Getenv("GITHUB_REPOSITORY"))
	if repo == "" {
		repo = strings.TrimSpace(os.Getenv("FORGEJO_REPOSITORY"))
	}
	owner, name, ok := strings.Cut(repo, "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return "", fmt.Errorf("dépôt ForgeJo refusé")
	}
	return url.PathEscape(owner) + "/" + url.PathEscape(name), nil
}

// forgejoClient talks only to the configured API and refuses redirects.
func forgejoClient() *http.Client {
	return &http.Client{
		Timeout: uploadTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return fmt.Errorf("redirection ForgeJo refusée")
		},
	}
}

// getReleaseByTag returns the release id, or 0 when the tag has no release.
func getReleaseByTag(client *http.Client, api, token, repo, tag string) (int64, error) {
	status, body, err := apiCall(client, apiTimeout, http.MethodGet, api+"/repos/"+repo+"/releases/tags/"+url.PathEscape(tag), token, "", nil)
	if err != nil {
		return 0, err
	}
	if status == http.StatusNotFound {
		return 0, nil
	}
	if status != http.StatusOK {
		return 0, fmt.Errorf("lecture de la release refusée")
	}
	var rel struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(body, &rel); err != nil || rel.ID == 0 {
		return 0, fmt.Errorf("release illisible")
	}
	return rel.ID, nil
}

// deleteReleaseByTag removes the release and keeps going when it is already gone.
func deleteReleaseByTag(client *http.Client, api, token, repo, tag string) error {
	status, _, err := apiCall(client, apiTimeout, http.MethodDelete, api+"/repos/"+repo+"/releases/tags/"+url.PathEscape(tag), token, "", nil)
	if err != nil {
		return err
	}
	if status != http.StatusNoContent && status != http.StatusNotFound {
		return fmt.Errorf("suppression de la release refusée")
	}
	return nil
}

// deleteTag removes the git tag so unstable can point at the new commit.
func deleteTag(client *http.Client, api, token, repo, tag string) error {
	status, _, err := apiCall(client, apiTimeout, http.MethodDelete, api+"/repos/"+repo+"/tags/"+url.PathEscape(tag), token, "", nil)
	if err != nil {
		return err
	}
	if status != http.StatusNoContent && status != http.StatusNotFound {
		return fmt.Errorf("suppression de l'étiquette refusée")
	}
	return nil
}

// createRelease opens the release and returns its id.
func createRelease(client *http.Client, api, token, repo, tag, title, notes string, prerelease bool, sha string) (int64, error) {
	payload := map[string]any{
		"tag_name":   tag,
		"name":       title,
		"body":       notes,
		"draft":      false,
		"prerelease": prerelease,
	}
	if strings.TrimSpace(sha) != "" {
		payload["target_commitish"] = sha
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}
	status, body, err := apiCall(client, apiTimeout, http.MethodPost, api+"/repos/"+repo+"/releases", token, "application/json", bytes.NewReader(raw))
	if err != nil {
		return 0, err
	}
	if status != http.StatusCreated && status != http.StatusOK {
		return 0, fmt.Errorf("création de la release refusée")
	}
	var rel struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(body, &rel); err != nil || rel.ID == 0 {
		return 0, fmt.Errorf("release créée illisible")
	}
	return rel.ID, nil
}

// uploadAsset attaches one file under its base name.
func uploadAsset(client *http.Client, api, token, repo string, id int64, path string) error {
	name := filepath.Base(path)
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("attachment", name)
	if err != nil {
		return err
	}
	if _, err := io.Copy(part, file); err != nil {
		return err
	}
	if err := form.Close(); err != nil {
		return err
	}
	endpoint := fmt.Sprintf("%s/repos/%s/releases/%d/assets?name=%s", api, repo, id, url.QueryEscape(name))
	status, _, err := apiCall(client, uploadTimeout, http.MethodPost, endpoint, token, form.FormDataContentType(), bytes.NewReader(body.Bytes()))
	if err != nil {
		return err
	}
	if status != http.StatusCreated && status != http.StatusOK {
		return fmt.Errorf("envoi de %s refusé", name)
	}
	return nil
}

// apiCall sends one authenticated request and reads a bounded reply.
func apiCall(client *http.Client, timeout time.Duration, method, rawURL, token, contentType string, body io.Reader) (int, []byte, error) {
	req, err := http.NewRequest(method, rawURL, body)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "token "+token)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	client.Timeout = timeout
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	reply, err := io.ReadAll(io.LimitReader(resp.Body, maxAPIBody+1))
	if err != nil {
		return 0, nil, err
	}
	if len(reply) > maxAPIBody {
		return 0, nil, fmt.Errorf("réponse ForgeJo trop grande")
	}
	return resp.StatusCode, reply, nil
}
