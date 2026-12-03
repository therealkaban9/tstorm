# tstorm

Go-генератор синтетических метрик, логов и трейсов для проверки observability-пайплайнов.

- [Техническое задание](tstorm-agent-plan.md)
- [План реализации](plan.md)
- [Практики разработки Go-генератора](docs/best-practices/0001-golang-best-practices.md)

## Локальная сборка

Зафиксированный Go toolchain указан в `go.mod`.

```sh
go build -o ./bin/tstorm ./cmd/tstorm
./bin/tstorm
```
