package main

import (
	"fmt"
	"log/slog"
	"os"
)

func main() {
	if len(os.Args) == 2 {
		switch os.Args[1] {
		case "healthcheck":
			if err := runHealthcheck(); err != nil {
				os.Exit(1)
			}
			return
		case "bootstrap-admin-password-once":
			if err := runBootstrapAdminPasswordOnce(); err != nil {
				fmt.Fprintf(os.Stderr, "не удалось получить первоначальный пароль администратора: %v\n", err)
				os.Exit(1)
			}
			return
		}
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err := run(logger); err != nil {
		logger.Error("приложение завершилось с ошибкой", "error", err)
		os.Exit(1)
	}
}
