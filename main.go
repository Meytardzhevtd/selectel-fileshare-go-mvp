package main

import (
	"context"
	"embed"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

//go:embed web/*
var webFiles embed.FS

type app struct {
	db     *pgxpool.Pool
	s3     *minio.Client
	bucket string
	secret string
	invite string
}

func required(name string) string {
	value := os.Getenv(name)
	if value == "" {
		log.Fatalf("missing %s", name)
	}
	return value
}

func main() {
	secret, invite := required("JWT_SECRET"), required("INVITE_CODE")
	if len(secret) < 32 || len(invite) < 6 {
		log.Fatal("JWT_SECRET must have 32+ chars and INVITE_CODE 6+ chars")
	}

	ctx := context.Background()
	db, err := pgxpool.New(ctx, required("DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	if err := db.Ping(ctx); err != nil {
		log.Fatal(err)
	}
	if err := initDB(ctx, db); err != nil {
		log.Fatal(err)
	}

	endpoint, err := url.Parse(required("S3_ENDPOINT"))
	if err != nil || endpoint.Host == "" || (endpoint.Scheme != "http" && endpoint.Scheme != "https") || endpoint.Path != "" {
		log.Fatal("S3_ENDPOINT must be a base URL, for example https://s3.ru-3.storage.selcloud.ru")
	}
	lookup := minio.BucketLookupDNS
	if os.Getenv("S3_PATH_STYLE") == "true" {
		lookup = minio.BucketLookupPath
	}
	s3, err := minio.New(endpoint.Host, &minio.Options{
		Creds:  credentials.NewStaticV4(required("S3_ACCESS_KEY"), required("S3_SECRET_KEY"), ""),
		Secure: endpoint.Scheme == "https", Region: os.Getenv("S3_REGION"), BucketLookup: lookup,
	})
	if err != nil {
		log.Fatal(err)
	}
	bucket := required("S3_BUCKET")
	for i := 0; i < 30; i++ {
		ok, err := s3.BucketExists(ctx, bucket)
		if err == nil && ok {
			break
		}
		if i == 29 {
			log.Fatalf("S3 bucket unavailable: %v", err)
		}
		time.Sleep(2 * time.Second)
	}

	a := &app{db: db, s3: s3, bucket: bucket, secret: secret, invite: invite}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if a.db.Ping(r.Context()) != nil {
			http.Error(w, "database unavailable", 503)
			return
		}
		fmt.Fprintln(w, "ok")
	})
	mux.HandleFunc("POST /api/register", a.register)
	mux.HandleFunc("POST /api/login", a.login)
	mux.HandleFunc("GET /api/me", a.me)
	mux.HandleFunc("GET /api/public", a.publicFiles)
	mux.HandleFunc("POST /api/files", a.upload)
	mux.HandleFunc("GET /api/files/{code}", a.fileInfo)
	mux.HandleFunc("GET /api/files/{code}/download", a.download)
	mux.Handle("GET /web/", http.FileServer(http.FS(webFiles)))
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" && !strings.HasPrefix(r.URL.Path, "/f/") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		page, _ := webFiles.ReadFile("web/index.html")
		_, _ = w.Write(page)
	})
	log.Println("Fileshare listening on :8080")
	log.Fatal((&http.Server{Addr: ":8080", Handler: mux, ReadHeaderTimeout: 5 * time.Second}).ListenAndServe())
}
