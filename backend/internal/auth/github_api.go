package auth

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

const githubAPI = "https://api.github.com"
const githubMaxResponse = 1 << 20

var errGitHubProfile = errors.New("GitHub account information is unavailable")

func (f *githubFlow) userID(ctx context.Context, token string) (int64, error) {
	var profile struct {
		ID int64 `json:"id"`
	}
	if err := f.getGitHubJSON(ctx, githubAPI+"/user", token, &profile); err != nil || profile.ID <= 0 {
		return 0, errGitHubProfile
	}
	return profile.ID, nil
}

func (f *githubFlow) primaryEmail(ctx context.Context, token string) (string, error) {
	var emails []struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary"`
		Verified bool   `json:"verified"`
	}
	if err := f.getGitHubJSON(ctx, githubAPI+"/user/emails?per_page=100", token, &emails); err != nil {
		return "", err
	}
	primary := ""
	for _, address := range emails {
		if !address.Primary {
			continue
		}
		if primary != "" || !address.Verified {
			return "", errGitHubProfile
		}
		var err error
		primary, err = normalizeEmail(address.Email)
		if err != nil {
			return "", errGitHubProfile
		}
	}
	if primary == "" {
		return "", errGitHubProfile
	}
	return primary, nil
}

func (f *githubFlow) getGitHubJSON(ctx context.Context, address, token string, dst any) error {
	if token == "" || len(token) > 4096 || strings.ContainsFunc(token, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return errGitHubProfile
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return errGitHubProfile
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "MindOS")
	resp, err := f.client.HTTP.Do(req)
	if err != nil {
		return errGitHubProfile
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.ContentLength > githubMaxResponse {
		return errGitHubProfile
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, githubMaxResponse+1))
	if err != nil || len(body) > githubMaxResponse || json.Unmarshal(body, dst) != nil {
		return errGitHubProfile
	}
	return nil
}
