# tstorm

Go-генератор синтетических метрик, логов и трейсов для проверки observability-пайплайнов.

- [Техническое задание](tstorm-agent-plan.md)
- [План реализации](plan.md)
- [Практики разработки Go-генератора](docs/best-practices/0001-golang-best-practices.md)
- [Матрица протоколов](docs/protocols.md)
- [Руководство по расширению](docs/extensions.md)
- [Результаты performance-проверок](docs/performance.md)
- [Tracing storage: профили, 5 000 трейсов/с и Kubernetes Job](docs/trace-load.md)

## Локальная сборка

Зафиксированный Go toolchain указан в `go.mod`.

```sh
go build -o ./bin/tstorm ./cmd/tstorm
./bin/tstorm --help
./bin/tstorm version
```

Для разработки используйте `make check`, `make test-race` и `make test-cover`.
`make fuzz` запускает обнаруженные fuzz-тесты. `make bench` сохраняет результат в
`bin/test-results/bench.txt`. Сравнение запускается через
`make bench-compare BASELINE=<путь-к-базовому-замеру>`. Для профиля укажите пакет и
фильтр бенчмарка, например `make profile-cpu PKG=./internal/<пакет> BENCH=<имя>`.
`make test-integration` и `make test-e2e` используют отдельные build tags.

## Конфигурация

```sh
./bin/tstorm config init > local.yaml
./bin/tstorm config validate --config local.yaml
./bin/tstorm config render --config local.yaml
./bin/tstorm inspect cardinality --config local.yaml
```

Эти команды работают локально. Порядок настроек — явно заданные флаги,
переменные `TSTORM_*`, значения YAML и defaults. Значения YAML могут ссылаться на
окружение через `${NAME}`; токены экспортёров задаются через `auth.token_env`.
`config render` скрывает разрешённые токены и query-параметры endpoint.
YAML anchors поддерживаются в пределах лимитов загрузчика; merge keys запрещены.
`make schema` обновляет [JSON Schema](schemas/config.v1.schema.json).

## Первый локальный прогон

```sh
./bin/tstorm list profiles
./bin/tstorm run logs --config configs/examples/logs.yaml --duration 1s --rate 1000
```

Пример использует `discard`. Чтобы получить NDJSON в stdout, замените тип
экспортёра в YAML на `stdout`. Для записи в файл задайте `type: file` и `path`.
Команда `run logs` выполняет один pipeline с одним экспортёром. Доступные стили выводит `tstorm list log-styles`. Веса
задаются в `generators.<name>.styles`. Multiline сохраняется в одном NDJSON-событии.
Итоговый JSON-отчёт пишется в stderr. Параметр
`--dry-run` выводит проверенный сценарий без открытия экспортёра.

При SIGINT или SIGTERM CLI останавливает планирование, завершает очередь в
пределах `runtime.shutdown_timeout`, пишет итоговый отчёт и возвращает код 130.
Проверить этот путь можно через `make test-e2e`.

## Синтетический scrape

```sh
./bin/tstorm serve prometheus --config configs/examples/scrape.yaml
curl -fsS http://127.0.0.1:9091/metrics
```

Команда поддерживает фиксированный каталог counter, gauge, classic histogram
и summary. Веса `metric_types` распределяют логические серии. Один update
histogram или summary публикует связанную группу серий. Снимки
обновляются по профилю нагрузки с интервалом `--refresh` независимо от частоты
scrape. Формат Prometheus Text 0.0.4 или OpenMetrics 1.0 выбирается заголовком
`Accept`.

В генераторе метрик можно задать `labels: {node: {cardinality: 5}, zone:
{cardinality: 2}}`. До десяти уникальных сочетаний используется отдельно
для каждого семейства. При заданных доменах синтетическая метка `series`
заменяется сконфигурированными метками. При недостаточном числе сочетаний
запуск завершится ошибкой валидации.

Для pull и файловых снимков `cardinality.churn_per_second` заменяет ряды
по очереди, меняя метку `generation` и сбрасывая накопительное состояние.
Каждый снимок содержит только активные ряды. Замены между двумя снимками
схлопываются в последнее поколение.

Для файлового снимка укажите у экспортёра `type: file`, `path` и
`encoding: prometheus_text` либо `encoding: openmetrics_text`. Команда
`serve prometheus` обновляет файл атомарно с интервалом `--refresh`.
Файловый режим работает без HTTP-слушателя.

Reference sandbox требует Docker Engine и Docker Compose. Prometheus принимает
метрики на двух scrape jobs и доступен на `127.0.0.1:9092`. tstorm отдаёт
синтетический scrape на `127.0.0.1:9091`.

```sh
make sandbox-prometheus-up
make test-prometheus
make sandbox-prometheus-down
```

Проверка ждёт сохранённых серий в Prometheus и читает их через PromQL. При
других портах задайте `TSTORM_SCRAPE_PORT`, `TSTORM_PROMETHEUS_PORT` и
`TSTORM_PROMETHEUS_URL` для тестового запроса.

Для записи финального отчёта локального прогона укажите в YAML
`report: {enabled: true, interval: 1s, output: ./report.json}`. Отчёт содержит
плановый и фактический темп, максимум очереди, верхние границы перцентилей
экспорта, пиковое потребление памяти и причину завершения.

## Проверка Remote Write

```sh
make sandbox-victoriametrics-up
make test-victoriametrics
make sandbox-victoriametrics-down
```

Тест отправляет подготовленные counter, gauge и classic histogram через
реализацию Remote Write 1.0 и проверяет значения запросами к VictoriaMetrics.
Порт по умолчанию — `127.0.0.1:8428`. CLI также отправляет counter и gauge через сценарий с одним воркером.
Запускайте его после старта локального VictoriaMetrics:

```sh
./bin/tstorm run metrics --config configs/examples/remote-write.yaml
```

Ответ Remote Write подтверждает HTTP-обмен. Сводка относит эти samples
к `unknown_samples`, поскольку протокол не подтверждает отдельные записи.
Для проверки сохранения используется запрос к VictoriaMetrics.
[Спецификация Remote Write 1.0](https://prometheus.io/docs/specs/prw/remote_write_spec/)

## Синтетические трейсы и Tempo

```sh
make sandbox-tempo-up
./bin/tstorm run traces --config configs/examples/traces-tempo.yaml --duration 5s
make test-tempo
make sandbox-tempo-down
```

Команда принимает темп в traces/s и показывает доставку в spans. Тест отправляет
трейсы через OTLP HTTP и gRPC и извлекает их по trace ID.

## Синтетические логи в VictoriaLogs

```sh
make sandbox-victorialogs-up
./bin/tstorm run logs --config configs/examples/logs-victorialogs.yaml --duration 5s
make test-victorialogs
make sandbox-victorialogs-down
```

Экспортёр поддерживает gzip и использует `service` как поле потока. Тест
проверяет JSON, Nginx и multiline события Python и Java через API запросов.

## Прямой экспорт трейсов в VictoriaTraces

```sh
make sandbox-victoriatraces-up
./bin/tstorm run traces --config configs/examples/traces-victoriatraces.yaml --duration 5s
make test-victoriatraces
make sandbox-victoriatraces-down
```

Экспорт идёт через OTLP HTTP. E2E проверяет операцию и сервис по ID трейса
в Jaeger API на том же HTTP-порту.

В конфигурации trace generator `events: {min_count: 0, max_count: 4}`
добавляет до четырёх событий внутри каждого span. При
`links: {probability: 0.05}` выбранные spans ссылаются на корневой span
предыдущего синтетического трейса. Первый трейс создаётся без ссылок.

## Сценарий с несколькими сигналами

```sh
./bin/tstorm run mixed --config configs/examples/mixed.yaml --duration 1s
```

Метрики, логи и трейсы работают независимо и используют общий бюджет очередей.
Сводка в stderr содержит результат по каждому pipeline. Для общего бюджета
доступны политики `drop_newest`, `drop_oldest` и `fail`.

## Сценарий через OpenTelemetry Collector

```sh
make sandbox-collector-up
./bin/tstorm run mixed --config configs/examples/mixed-collector.yaml
make test-collector
make sandbox-collector-down
```

Collector принимает OTLP HTTP на `4318` и OTLP gRPC на `4317`. Проверка читает
метрики из VictoriaMetrics, логи из VictoriaLogs и трейсы по ID из Tempo и VictoriaTraces.
Прямые OTLP-порты Tempo на хосте — `14318` и `14317`.

## Инспекция и benchmark CLI

```sh
./bin/tstorm list exporters
./bin/tstorm list span-providers
./bin/tstorm inspect payload --config configs/examples/logs.yaml --count 3
./bin/tstorm benchmark pipeline --config configs/examples/mixed.yaml --duration 1s
```

Команда benchmark сохраняет заданный профиль нагрузки и использует discard
для всех выбранных pipeline. Для микробенчмарков используйте `make bench`.

## Полный локальный sandbox

```sh
make sandbox-up
make sandbox-status
docker compose --profile core --profile loadgen up -d --build tstorm-loadgen
make test-collector
make sandbox-down
```

`make sandbox-up` ждёт готовности локальных endpoints. Повторить проверку
можно через `make sandbox-wait`. Для медленного запуска увеличьте
`TSTORM_SANDBOX_READY_TIMEOUT` в секундах.

Grafana доступна на `http://127.0.0.1:3000` в режиме Viewer. Дашборд
`tstorm sandbox` читает показатели генератора из локального Prometheus.
Контейнер `tstorm-loadgen` генерирует три сигнала в течение двух минут.
Для просмотра графиков после его остановки выберите диапазон,
который включает время прогона.

`make demo-metrics`, `make demo-logs`, `make demo-traces` и `make demo-mixed`
запускают сценарии с хоста. `make sandbox-logs` выводит логи контейнеров.
`make sandbox-down` сохраняет данные. `make sandbox-reset` удаляет тома
локального sandbox вместе с накопленными данными.

## Размер синтетического сообщения

Для стиля `json` генератор логов принимает `message_size` и `severity`
в секции настроек генератора.

```yaml
severity: {debug: 10, info: 70, warn: 15, error: 4, fatal: 1}
message_size: {distribution: lognormal, min_bytes: 128, max_bytes: 4096, mean_bytes: 1024}
```

Длина относится к UTF-8 телу сообщения до JSON или OTLP-кодирования.
`constant` требует равных границ, `uniform` использует обе границы,
а `lognormal` требует среднее или медиану. Для lognormal эти параметры
относятся к исходному распределению до округления и применения границ.

## Closed-loop нагрузка для логов

```sh
./bin/tstorm run logs --config configs/examples/logs-closed-loop.yaml
```

`scheduler.mode: closed_loop` запускает один batch на воркер и выдаёт
следующий после завершения отправки предыдущего. Размер задания задаёт
`batch.max_items`, а `batch.max_bytes` может разделить его на несколько
запросов. Очередь резервирует место для одного полного задания на воркер.
Профиль rate в этом режиме не управляет темпом. В отчёте
`generated_rate` показывает записи/с, а `export_attempt_rate` — попытки
отправки/с. Пример использует локальную VictoriaLogs.

## Сетевые сбои в sandbox

```sh
make sandbox-faults-up
make test-faults
make sandbox-faults-down
```

Профиль запускает Toxiproxy перед VictoriaLogs. Тест добавляет задержку
ответа и TCP reset, проверяет лимит повторов и удаляет созданные правила
после каждого прогона. Используйте отдельный Compose-проект для параллельных
прогонов. [Документация Toxiproxy](https://github.com/Shopify/toxiproxy)

## Синтетические логи по TCP

```sh
./bin/tstorm run logs --config configs/examples/logs-syslog-tcp.yaml --duration 5s
```

Пример ожидает локальный syslog-приёмник на `127.0.0.1:1514`. Формат кадров
использует длину сообщения в байтах по RFC 6587. Один TCP socket может
передавать много батчей, а число соединений ограничено воркерами и
`transport.max_in_flight`. Записи учитываются как `unknown`, поскольку
plain TCP syslog не подтверждает их приём приложением. Для фактического
темпа используйте `generated_rate` в записях/с и `export_attempt_rate`
в попытках отправки батча/с.
[RFC 6587](https://www.rfc-editor.org/rfc/rfc6587.html)

Для UDP замените `type: syslog_tcp` на `type: syslog_udp` и укажите адрес
UDP-приёмника. Одна датаграмма содержит одно сообщение, ограниченное 480
байтами для совместимости с минимальным размером приёмника IPv4.
[RFC 5426](https://www.rfc-editor.org/rfc/rfc5426.html)
