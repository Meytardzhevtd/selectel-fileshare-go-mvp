package main

import (
	"crypto/rand"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/minio/minio-go/v7"
)

const maxFileSize = 10 << 20 // 10 MiB

type fileInfo struct {
	Code      string    `json:"code"`
	Name      string    `json:"name"`
	Size      int64     `json:"size"`
	Owner     string    `json:"owner"`
	Public    bool      `json:"public"`
	CreatedAt time.Time `json:"created_at"`
	URL       string    `json:"url"`
	ObjectKey string    `json:"-"`
	OwnerID   int64     `json:"-"`
	Allowed   []string  `json:"-"`
}

func randomID(size int) string {
	data := make([]byte, size)
	if _, err := rand.Read(data); err != nil {
		log.Fatal(err)
	}
	return b64.EncodeToString(data)
}

func (a *app) publicFiles(w http.ResponseWriter, r *http.Request) {
	rows, err := a.db.Query(r.Context(), `
		SELECT f.code,f.filename,f.size_bytes,u.username,f.created_at
		FROM files f JOIN users u ON u.id=f.owner_id
		WHERE f.is_public ORDER BY f.created_at DESC LIMIT 15`)
	if err != nil {
		apiError(w, 500, "Ошибка БД")
		return
	}
	defer rows.Close()
	result := []fileInfo{}
	for rows.Next() {
		var f fileInfo
		if rows.Scan(&f.Code, &f.Name, &f.Size, &f.Owner, &f.CreatedAt) != nil {
			apiError(w, 500, "Ошибка БД")
			return
		}
		f.Public, f.URL = true, "/f/"+f.Code
		result = append(result, f)
	}
	if rows.Err() != nil {
		apiError(w, 500, "Ошибка БД")
		return
	}
	jsonResponse(w, 200, result)
}

func (a *app) upload(w http.ResponseWriter, r *http.Request) {
	ownerID := a.requireUser(w, r)
	if ownerID == 0 {
		return
	}
	// Parsing stays in memory: the entire request is capped below the memory threshold.
	r.Body = http.MaxBytesReader(w, r.Body, maxFileSize+1<<20)
	if err := r.ParseMultipartForm(maxFileSize + 1<<20); err != nil {
		apiError(w, 413, "Файл слишком большой или неверная форма")
		return
	}
	defer r.MultipartForm.RemoveAll()

	file, header, err := r.FormFile("file")
	if err != nil {
		apiError(w, 400, "Выберите файл")
		return
	}
	defer file.Close()
	if header.Size < 1 || header.Size > maxFileSize {
		apiError(w, 413, "Размер файла: до 10 МиБ")
		return
	}
	name := path.Base(strings.ReplaceAll(header.Filename, "\\", "/"))
	if len(name) == 0 || len(name) > 180 || name == "." || name == ".." || strings.ContainsAny(name, "\r\n") {
		apiError(w, 400, "Неверное имя файла")
		return
	}
	visibility := r.FormValue("visibility")
	if visibility != "public" && visibility != "restricted" {
		apiError(w, 400, "Выберите доступ")
		return
	}

	allowed := []string{}
	if visibility == "restricted" {
		var owner string
		if a.db.QueryRow(r.Context(), `SELECT username FROM users WHERE id=$1`, ownerID).Scan(&owner) != nil {
			apiError(w, 500, "Ошибка БД")
			return
		}
		for _, item := range strings.Split(r.FormValue("recipients"), ",") {
			name := strings.ToLower(strings.TrimSpace(item))
			if !validUsername(name) {
				apiError(w, 400, "Неверный логин получателя")
				return
			}
			if name == owner || slices.Contains(allowed, name) {
				continue
			}
			var exists bool
			if a.db.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM users WHERE username=$1)`, name).Scan(&exists) != nil || !exists {
				apiError(w, 400, "Получатель "+name+" не зарегистрирован")
				return
			}
			allowed = append(allowed, name)
			if len(allowed) > 10 {
				apiError(w, 400, "Максимум 10 получателей")
				return
			}
		}
		if len(allowed) == 0 {
			apiError(w, 400, "Укажите получателей")
			return
		}
	}

	code, key := randomID(6), "files/"+randomID(16)
	_, err = a.s3.PutObject(r.Context(), a.bucket, key, file, header.Size, minio.PutObjectOptions{
		ContentType: "application/octet-stream", DisableMultipart: true,
	})
	if err != nil {
		log.Printf("S3 upload: %v", err)
		apiError(w, 502, "Ошибка S3")
		return
	}
	_, err = a.db.Exec(r.Context(), `
		INSERT INTO files (code,object_key,filename,size_bytes,owner_id,is_public,allowed_users)
		VALUES ($1,$2,$3,$4,$5,$6,$7)`, code, key, name, header.Size, ownerID, visibility == "public", allowed)
	if err != nil {
		_ = a.s3.RemoveObject(r.Context(), a.bucket, key, minio.RemoveObjectOptions{})
		log.Printf("DB insert: %v", err)
		apiError(w, 500, "Не удалось сохранить ссылку")
		return
	}
	jsonResponse(w, 201, map[string]string{"url": "/f/" + code})
}

func (a *app) allowedFile(w http.ResponseWriter, r *http.Request) (fileInfo, bool) {
	code := r.PathValue("code")
	if len(code) != 8 {
		apiError(w, 404, "Файл не найден")
		return fileInfo{}, false
	}
	var f fileInfo
	err := a.db.QueryRow(r.Context(), `
		SELECT f.filename,f.size_bytes,f.is_public,f.allowed_users,f.object_key,f.owner_id,u.username,f.created_at
		FROM files f JOIN users u ON u.id=f.owner_id WHERE f.code=$1`, code).
		Scan(&f.Name, &f.Size, &f.Public, &f.Allowed, &f.ObjectKey, &f.OwnerID, &f.Owner, &f.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		apiError(w, 404, "Файл не найден")
		return f, false
	}
	if err != nil {
		apiError(w, 500, "Ошибка БД")
		return f, false
	}
	if !f.Public {
		id := a.userID(r)
		if id == 0 {
			apiError(w, 401, "Для этого файла нужен вход")
			return f, false
		}
		if id != f.OwnerID {
			var username string
			if a.db.QueryRow(r.Context(), `SELECT username FROM users WHERE id=$1`, id).Scan(&username) != nil || !slices.Contains(f.Allowed, username) {
				apiError(w, 403, "Нет доступа к файлу")
				return f, false
			}
		}
	}
	f.Code, f.URL = code, "/f/"+code
	return f, true
}

func (a *app) fileInfo(w http.ResponseWriter, r *http.Request) {
	f, ok := a.allowedFile(w, r)
	if ok {
		jsonResponse(w, 200, f)
	}
}

func (a *app) download(w http.ResponseWriter, r *http.Request) {
	f, ok := a.allowedFile(w, r)
	if !ok {
		return
	}
	object, err := a.s3.GetObject(r.Context(), a.bucket, f.ObjectKey, minio.GetObjectOptions{})
	if err != nil {
		apiError(w, 502, "Ошибка S3")
		return
	}
	defer object.Close()
	if _, err := object.Stat(); err != nil {
		apiError(w, 502, "Файл не найден в S3")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": f.Name}))
	w.Header().Set("Content-Length", strconv.FormatInt(f.Size, 10))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	if _, err := io.Copy(w, object); err != nil {
		log.Printf("S3 download: %v", err)
	}
}
