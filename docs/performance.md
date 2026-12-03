# Performance smoke базовых компонентов

Проверка 4 декабря 2026 на macOS arm64, Apple M4 Pro, Go 1.27.4. Три коротких
прогона по 100 мс, `GOMAXPROCS` 1 и 4. В таблице приведены медианы для 4.
Это локальные ориентиры для воспроизведения и профилирования. Регрессионный
baseline на контролируемых 8 vCPU / 16 GiB и длительный soak остаются в плане.

```sh
go version
go test -tags=integration -run='^$' \
  -bench='Benchmark(LogStrings|StringConstruction|FixedWorkers|SchedulerFanoutDiscard|HTTPExporter|GRPCExporter|OTLPProtoMarshal|GRPCInProcess)$' \
  -benchmem -benchtime=100ms -count=3 -cpu=1,4 \
  ./internal/telemetry/logs ./internal/engine ./internal/exporter
```

| Сценарий | ns/op | B/op | allocs/op | Дополнительные показатели |
| --- | ---: | ---: | ---: | --- |
| Строка из префикса и числа, переиспользуемый `[]byte` | 8,46 | 0 | 0 | 55 байт на операцию |
| Те же данные, результат `string` через `strings.Builder` | 22,66 | 64 | 1 | 55 байт на операцию |
| JSON-лог | 13,05 | 0 | 0 | Параллельное кодирование готовой записи |
| Multiline stacktrace в JSON | 101,2 | 0 | 0 | Параллельное кодирование |
| Крупный UTF-8 payload в JSON | 4 757 | 3 | 0 | Буфер выделяется на участника бенчмарка |
| Очередь и 4 воркера | 182,3 | 2 | 0 | Отправка и обработка одного элемента |
| Scheduler → fan-out → 2 discard sinks | 4 692 | 332 | 6 | 10 batch ticks на операцию, есть пропуски при насыщении |
| HTTP/1.1 TLS, прогретый пул, 128 записей | 12 778 | 6 350 | 76 | 78 260 req/s, p99 ≤ 262 мкс |
| HTTP/2 TLS, прогретый пул, 128 записей | 20 433 | 7 284 | 87 | 48 940 req/s, p99 ≤ 262 мкс |
| OTLP gRPC TLS, прогретый channel, 128 записей | 39 879 | 51 759 | 676 | 25 076 req/s, p99 ≤ 524 мкс |
| OTLP gRPC TLS, новый channel, 128 записей | 431 743 | 297 498 | 2 201 | 2 316 req/s, p99 ≤ 4 194 мкс |

В тесте fan-out время симулируется, а payload подготовлен заранее. HTTP и gRPC
запускают отправителя и простой loopback-приёмник в одном тестовом процессе.
Аллокации транспорта включают обе стороны. Показатель p99 — верхняя граница
корзины, а `ns/op` отражает пропускную способность параллельного бенчмарка.

Для сравнения изменений используйте совместимые файлы результатов
`make bench BENCH_TAGS=integration` и `make bench-compare BASELINE=<путь>`.
CPU и heap профили снимаются отдельным прогоном через `make profile-cpu` и
`make profile-heap` с указанием `PKG`, `BENCH` и, для сетевых случаев,
`BENCH_TAGS=integration`.
