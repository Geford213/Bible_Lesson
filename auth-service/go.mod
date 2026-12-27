module github.com/Quantum103/Tele_arch/auth-service

go 1.27.0

require (
	github.com/Quantum103/Tele_arch/shared v0.0.0
	github.com/redis/go-redis/v9 v9.23.0
)

replace github.com/Quantum103/Tele_arch/shared => ../shared
