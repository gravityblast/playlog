# Helpers for building playlog and running it as a systemd service.
#
# Run these as your normal user (not with "sudo make"): the targets call sudo
# themselves where needed, and the service must run as the user that ran
# "playlog login".
#
#   make              build ./playlog
#   make test         run the tests
#   make install      build and copy the binary to /usr/local/bin
#   make service      install and start the systemd service (Linux)
#   make status       show whether the service is running
#   make logs         follow the service logs (Ctrl+C to stop watching)
#   make update       git pull, rebuild, reinstall and restart the service
#   make uninstall-service   stop and remove the service (keeps your data)

BIN        := playlog
PREFIX     := /usr/local
SERVICE    := playlog
UNIT_SRC   := contrib/playlog.service
UNIT_DST   := /etc/systemd/system/$(SERVICE).service
RUN_USER   := $(shell id -un)
RUN_HOME   := $(HOME)
VERSION    := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

.PHONY: build test install service status logs update uninstall-service check-user

build:
	go build -trimpath -ldflags "-X main.version=$(VERSION)" -o $(BIN) .

test:
	go test ./...

install: build
	sudo install -m 755 $(BIN) $(PREFIX)/bin/$(BIN)
	$(PREFIX)/bin/$(BIN) version

check-user:
	@if [ "$(RUN_USER)" = "root" ] && [ -n "$$SUDO_USER" ]; then \
		echo "Run make without sudo (the service would run as root instead of $$SUDO_USER)."; exit 1; \
	fi
	@if [ ! -f "$(RUN_HOME)/.playlog/token.json" ]; then \
		echo "No login found in $(RUN_HOME)/.playlog. Run 'playlog login' first."; exit 1; \
	fi

# Fill in the user and home directory, install the unit, then start it now and on every boot.
service: check-user
	@echo "Service will run as $(RUN_USER), with data in $(RUN_HOME)/.playlog"
	sed -e "s#/home/YOUR_USER#$(RUN_HOME)#" -e "s#YOUR_USER#$(RUN_USER)#g" $(UNIT_SRC) > $(SERVICE).service.tmp
	sudo install -m 644 $(SERVICE).service.tmp $(UNIT_DST)
	rm $(SERVICE).service.tmp
	sudo systemctl daemon-reload
	sudo systemctl enable --now $(SERVICE)
	systemctl status $(SERVICE) --no-pager

status:
	systemctl status $(SERVICE) --no-pager

logs:
	journalctl -u $(SERVICE) -f

update:
	git pull
	$(MAKE) install
	sudo systemctl restart $(SERVICE)
	systemctl status $(SERVICE) --no-pager

uninstall-service:
	sudo systemctl disable --now $(SERVICE)
	sudo rm -f $(UNIT_DST)
	sudo systemctl daemon-reload
	@echo "Service removed. Your data in $(RUN_HOME)/.playlog was not touched."
