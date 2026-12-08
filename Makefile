.PHONY: up down logs migrate-up migrate-down test test-go-disposable rebuild clean clean-build danger-clean-volumes backup-worker-build test-rustfs-credentials

up:
	docker compose up --build -d

down:
	docker compose down

logs:
	docker compose logs -f backend

migrate-up:
	docker compose --profile migrate run --rm migrate up

migrate-down:
	docker compose --profile migrate run --rm migrate down 1

test:
	docker compose run --rm -T backend go test -v ./...

rebuild:
	docker compose down
	docker compose build --no-cache
	docker compose up -d

# Safe cleanup: stops containers and removes temp build files WITHOUT deleting postgres_data or rustfs_data volumes!
clean: clean-build

clean-build:
	docker compose down
	rm -rf backend/tmp

# Destructive volume wipe requires explicit confirmation to protect PostgreSQL & RustFS data.
danger-clean-volumes:
	@echo "WARNING: This permanently deletes postgres_data and rustfs_data named volumes!"
	@printf "Type DELETE-ALL-VOLUMES to confirm: "; read confirm; \
	if [ "$$confirm" = "DELETE-ALL-VOLUMES" ]; then \
		docker compose down -v && rm -rf backend/tmp; \
	else \
		echo "Aborted. Named volumes preserved."; exit 1; \
	fi

backup-worker-build:
	docker compose build backup-worker

test-rustfs-credentials:
	python3 backend/scripts/check-rustfs-compose.py

# Run full Go backend test suite against a strictly disposable PostgreSQL + RustFS stack.
# Never touches persistent social-finance-* containers or port 5432.
test-go-disposable:
	@set -eu; \
	export TEST_DB_DISPOSABLE=1; \
	export TEST_DB_HOST=127.0.0.1; \
	export TEST_DB_PORT=55432; \
	export TEST_DB_NAME=phase4g_go_test; \
	export TEST_DB_USER=phase4g_test_user; \
	export TEST_DB_PASSWORD=phase4g_disposable_pw_only; \
	export TEST_DB_SSLMODE=disable; \
	export TEST_RUSTFS_PORT=19000; \
	export TEST_RUSTFS_CONSOLE_PORT=19001; \
	export TEST_RUSTFS_ROOT_ACCESS_KEY=phase4gtestkey; \
	export TEST_RUSTFS_ROOT_SECRET_KEY=phase4gtestsecret123; \
	export TEST_RUSTFS_BUCKET=phase4g-test-media; \
	export TEST_RUSTFS_ARCHIVE_BUCKET=phase4g-test-archive; \
	export TEST_RUSTFS_BACKUP_BUCKET=phase4g-test-backup; \
	export TEST_API_PORT=18080; \
	export TEST_BACKEND_URL=http://127.0.0.1:18080; \
	export TEST_JWT_SECRET=phase4g-disposable-jwt-secret-32chars; \
	export TEST_BOOTSTRAP_EMAIL=phase4g-admin@test.local; \
	export TEST_BOOTSTRAP_PASSWORD=Phase4GTestPass123!; \
	export TEST_BACKUP_SIGNING_KEY=phase4g-disposable-backup-signing-key; \
	PROJECT=sf-phase4g-go-test; \
	ROOT_DIR=$$(pwd); \
	cleanup() { docker compose -p "$$PROJECT" -f "$$ROOT_DIR/backend/docker-compose.go-test.yml" down -v --remove-orphans >/dev/null 2>&1 || true; }; \
	trap cleanup EXIT; \
	docker compose -p "$$PROJECT" -f backend/docker-compose.go-test.yml down -v --remove-orphans >/dev/null 2>&1 || true; \
	docker compose -p "$$PROJECT" -f backend/docker-compose.go-test.yml up -d --wait postgres rustfs; \
	docker compose -p "$$PROJECT" -f backend/docker-compose.go-test.yml run --rm migrate up; \
	docker compose -p "$$PROJECT" -f backend/docker-compose.go-test.yml exec -T postgres psql -U "$$TEST_DB_USER" -d "$$TEST_DB_NAME" -v ON_ERROR_STOP=1 -c "CREATE TABLE IF NOT EXISTS public.phase4g_disposable_marker (marker_key text PRIMARY KEY, marker_value text NOT NULL); INSERT INTO public.phase4g_disposable_marker (marker_key, marker_value) VALUES ('fixture_target', 'DISPOSABLE_FIXTURE_DB') ON CONFLICT (marker_key) DO UPDATE SET marker_value = EXCLUDED.marker_value; CREATE TABLE IF NOT EXISTS public.phase4d_disposable_marker (marker_key text PRIMARY KEY, marker_value text NOT NULL); INSERT INTO public.phase4d_disposable_marker (marker_key, marker_value) VALUES ('fixture_target', 'DISPOSABLE_FIXTURE_DB') ON CONFLICT (marker_key) DO UPDATE SET marker_value = EXCLUDED.marker_value;"; \
	(cd backend && go test -count=1 ./internal/devseed -run '^TestDevSeed_ExecutionAndIdempotency$$'); \
	(cd backend && DB_HOST="$$TEST_DB_HOST" DB_PORT="$$TEST_DB_PORT" DB_USER="$$TEST_DB_USER" DB_PASSWORD="$$TEST_DB_PASSWORD" DB_NAME="$$TEST_DB_NAME" DB_SSLMODE="$$TEST_DB_SSLMODE" FIXTURE_TARGET_CONFIRMED=true FIXTURE_EXPECTED_DB="$$TEST_DB_NAME" FIXTURE_EXPECTED_USER="$$TEST_DB_USER" FIXTURE_EXPECTED_MARKER="DISPOSABLE_FIXTURE_DB" E2E_TEST_PASSWORD='TestUser123!' E2E_SUPER_ADMIN_PASSWORD='TestUser123!' go run ./fixtures); \
	export TEST_SCOPED_RT_IDS=$$(docker compose -p "$$PROJECT" -f backend/docker-compose.go-test.yml exec -T postgres psql -U "$$TEST_DB_USER" -d "$$TEST_DB_NAME" -tA -c "SELECT string_agg(id::text, ',') FROM rts WHERE is_active = true;" | tr -d '\r\n'); \
	docker compose -p "$$PROJECT" -f backend/docker-compose.go-test.yml up -d --build api; \
	for i in $$(seq 1 45); do \
		if curl -fsS "$$TEST_BACKEND_URL/__test__/info" >/dev/null 2>&1; then break; fi; \
		sleep 1; \
	done; \
	cd backend && go test -count=1 -p 1 ./...
