SHELL := /bin/sh

MODULES := back/api-gateway back/auth/ms back/control-de-accesos/ms back/notificaciones/ms

# FLAGS permite pasar opciones extra a go test, por ejemplo: make test FLAGS="-run TestLogin -v"
FLAGS ?=

.DEFAULT_GOAL := help
.PHONY: help test test-v test-race cover vet fmt-check check \
	test-gateway test-auth test-accesos test-notificaciones

# Corre un comando en cada módulo; sigue con los demás si uno falla y al final devuelve error.
define each_module
	@failed=""; \
	for m in $(MODULES); do \
		echo "== $$m"; \
		(cd $$m && $(1)) || failed="$$failed $$m"; \
	done; \
	if [ -n "$$failed" ]; then echo "FALLÓ:$$failed"; exit 1; fi
endef

help: ## Muestra esta ayuda
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  make %-20s %s\n", $$1, $$2}'

test: ## Tests de todos los módulos
	$(call each_module,go test -count=1 $(FLAGS) ./...)

test-v: ## Tests mostrando cada caso "should x when y"
	$(call each_module,go test -count=1 -v $(FLAGS) ./...)

test-race: ## Tests con detector de carreras
	$(call each_module,go test -count=1 -race $(FLAGS) ./...)

cover: ## Tests con cobertura por paquete
	$(call each_module,go test -count=1 -cover $(FLAGS) ./...)

vet: ## go vet, incluyendo los archivos de integración
	$(call each_module,go vet ./... && go vet -tags integration ./...)

fmt-check: ## Falla si hay archivos sin gofmt
	$(call each_module,test -z "$$(gofmt -l .)" || { gofmt -l .; false; })

check: fmt-check vet test-race ## Verificación completa: formato, vet y tests con race

test-gateway: ## Tests de api-gateway
	cd back/api-gateway && go test -count=1 $(FLAGS) ./...

test-auth: ## Tests de auth
	cd back/auth/ms && go test -count=1 $(FLAGS) ./...

test-accesos: ## Tests de control-de-accesos
	cd back/control-de-accesos/ms && go test -count=1 $(FLAGS) ./...

test-notificaciones: ## Tests de notificaciones
	cd back/notificaciones/ms && go test -count=1 $(FLAGS) ./...
