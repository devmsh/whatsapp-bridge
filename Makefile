.PHONY: web build run dev dev-web typecheck

# Build the React UI into web/dist (embedded into the Go binary).
web:
	cd web && pnpm install && pnpm build

# Build the full single binary (web UI + bridge).
# GOEXPERIMENT=simd makes the embedding model (internal/embed) about 10x
# faster. The code also builds and works without it, only slower.
build: web
	GOEXPERIMENT=simd go build -o whatsapp-bridge-v2 .

# Run the bridge directly (uses whatever is currently in web/dist).
run:
	GOEXPERIMENT=simd go run .

# Frontend dev server with hot reload. Run `make run` in another terminal;
# Vite proxies /api to the bridge on :8082.
dev-web:
	cd web && pnpm dev

# Type-check the frontend without building.
typecheck:
	cd web && pnpm typecheck
