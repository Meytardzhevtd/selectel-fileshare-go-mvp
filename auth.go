package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

var b64 = base64.RawURLEncoding

type credentialsRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Invite   string `json:"invite"`
}

func jsonResponse(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func apiError(w http.ResponseWriter, status int, message string) {
	jsonResponse(w, status, map[string]string{"error": message})
}

func validUsername(name string) bool {
	if len(name) < 3 || len(name) > 24 {
		return false
	}
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_') {
			return false
		}
	}
	return true
}

func (a *app) token(id int64) string {
	header := b64.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	payload, _ := json.Marshal(map[string]any{"sub": strconv.FormatInt(id, 10), "exp": time.Now().Add(24 * time.Hour).Unix()})
	body := header + "." + b64.EncodeToString(payload)
	mac := hmac.New(sha256.New, []byte(a.secret))
	_, _ = mac.Write([]byte(body))
	return body + "." + b64.EncodeToString(mac.Sum(nil))
}

func (a *app) userID(r *http.Request) int64 {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || len(token) > 2048 {
		return 0
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] != b64.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`)) {
		return 0
	}
	mac := hmac.New(sha256.New, []byte(a.secret))
	_, _ = mac.Write([]byte(parts[0] + "." + parts[1]))
	sig, err := b64.DecodeString(parts[2])
	if err != nil || !hmac.Equal(mac.Sum(nil), sig) {
		return 0
	}
	body, err := b64.DecodeString(parts[1])
	if err != nil {
		return 0
	}
	var claims struct {
		Sub string `json:"sub"`
		Exp int64  `json:"exp"`
	}
	if json.Unmarshal(body, &claims) != nil || claims.Exp <= time.Now().Unix() {
		return 0
	}
	id, err := strconv.ParseInt(claims.Sub, 10, 64)
	if err != nil || id <= 0 {
		return 0
	}
	return id
}

func (a *app) requireUser(w http.ResponseWriter, r *http.Request) int64 {
	id := a.userID(r)
	if id == 0 {
		apiError(w, 401, "Сначала войдите в аккаунт")
	}
	return id
}

func (a *app) register(w http.ResponseWriter, r *http.Request) {
	var input credentialsRequest
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&input) != nil {
		apiError(w, 400, "Неверный JSON")
		return
	}
	input.Username = strings.ToLower(strings.TrimSpace(input.Username))
	if !validUsername(input.Username) || len(input.Password) < 8 || len(input.Password) > 72 {
		apiError(w, 400, "Логин: 3–24 латинских символа; пароль: 8–72 байта")
		return
	}
	if !hmac.Equal([]byte(input.Invite), []byte(a.invite)) {
		apiError(w, 403, "Неверный код приглашения")
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(input.Password), bcrypt.DefaultCost)
	if err != nil {
		apiError(w, 500, "Ошибка регистрации")
		return
	}
	var id int64
	err = a.db.QueryRow(r.Context(), `INSERT INTO users (username,password_hash) VALUES ($1,$2) ON CONFLICT DO NOTHING RETURNING id`, input.Username, string(hash)).Scan(&id)
	if err != nil {
		apiError(w, 409, "Логин занят или ошибка базы данных")
		return
	}
	jsonResponse(w, 201, map[string]string{"token": a.token(id), "username": input.Username})
}

func (a *app) login(w http.ResponseWriter, r *http.Request) {
	var input credentialsRequest
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&input) != nil {
		apiError(w, 400, "Неверный JSON")
		return
	}
	input.Username = strings.ToLower(strings.TrimSpace(input.Username))
	var id int64
	var hash string
	err := a.db.QueryRow(r.Context(), `SELECT id,password_hash FROM users WHERE username=$1`, input.Username).Scan(&id, &hash)
	if err != nil || bcrypt.CompareHashAndPassword([]byte(hash), []byte(input.Password)) != nil {
		apiError(w, 401, "Неверный логин или пароль")
		return
	}
	jsonResponse(w, 200, map[string]string{"token": a.token(id), "username": input.Username})
}

func (a *app) me(w http.ResponseWriter, r *http.Request) {
	id := a.requireUser(w, r)
	if id == 0 {
		return
	}
	var name string
	if a.db.QueryRow(r.Context(), `SELECT username FROM users WHERE id=$1`, id).Scan(&name) != nil {
		apiError(w, 401, "Пользователь не найден")
		return
	}
	jsonResponse(w, 200, map[string]string{"username": name})
}
