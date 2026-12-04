# Совместимость протоколов tstorm v1

| Путь | Полезная нагрузка | Компрессия и точность | Результат доставки | Проверенное окружение |
| --- | --- | --- | --- | --- |
| `serve prometheus`, Prometheus Text 0.0.4 | Counter, gauge, classic histogram, summary | Без компрессии, текущий snapshot без явного timestamp | Prometheus сам выполняет scrape | Prometheus из Compose, проверка PromQL |
| `serve prometheus`, OpenMetrics 1.0 | Те же типы, плюс metadata unit | Без компрессии, snapshot без явного timestamp | Scrape с выбором media type | Prometheus из Compose, проверка PromQL |
| `serve prometheus`, `file` | Prometheus Text или OpenMetrics | Полный файл заменяется атомарно | Snapshot опубликован после rename | Локальный CLI smoke |
| Remote Write 1.0 | CLI: counter и gauge. Кодировщик также раскладывает classic histogram и summary в простые ряды | Snappy block, timestamp в миллисекундах | HTTP 2xx учитывается как `unknown` | VictoriaMetrics, экспорт рядов через HTTP API |
| OTLP metrics HTTP/gRPC | Cumulative monotonic sum и gauge, resource/scope | HTTP protobuf без компрессии, gRPC с опциональным gzip, timestamp в наносекундах | OTLP partial success указывает число отклонённых точек | Collector → VictoriaMetrics по HTTP, gRPC loopback |
| OTLP logs HTTP/gRPC | Body, severity, resource service.name, scope | HTTP protobuf без компрессии, gRPC с опциональным gzip, timestamp в наносекундах | OTLP partial success указывает число отклонённых записей | Collector → VictoriaLogs по HTTP, gRPC loopback |
| OTLP traces HTTP/gRPC | Trace/span IDs, parents, timestamps, status, events и links | HTTP protobuf без компрессии, gRPC с опциональным gzip, timestamp в наносекундах | OTLP partial success указывает число отклонённых spans | Tempo напрямую по HTTP и gRPC. VictoriaTraces напрямую по HTTP. Оба через Collector |
| VictoriaLogs JSON Lines | NDJSON с полями `message`, `timestamp`, `service` | Опциональный gzip, RFC 3339 с дробными секундами | HTTP 2xx учитывается как `unknown` | VictoriaLogs, LogsQL после отправки |
| Локальные `stdout`, `file`, `discard` | По одному NDJSON-объекту на запись; discard также поддерживается для метрик и трейсов | Без транспортной компрессии | Успех локальной записи или обработки | Unit, CLI smoke |
| Syslog TCP | RFC 5424-style, длина кадра в байтах по RFC 6587 | Plain TCP, UTC, без компрессии | Успешная запись в socket учитывается как `unknown` | Loopback, проверка framing и повторного использования соединения |
| Syslog UDP | Одно RFC 5424-style сообщение на датаграмму | Plain UDP, до 480 байт, без компрессии | Запись в socket учитывается как `unknown` | Loopback, проверка границ датаграмм |

## Ограничения

- CLI push отправляет scalar metrics. Native и gauge histograms, exemplars и
  stale markers в отправке пока отсутствуют.
- `active_series` задаёт число логических рядов. Histogram и summary расширяют
  один логический update в несколько строк при pull.
- OTLP rejection counts не идентифицируют отдельные записи. Клиент не
  повторяет батч после частичного подтверждения.
- Повтор отправки записи с `unknown` требует явного `retry_unknown`.
  Повтор после таймаута может дать дубликат.
- TLS работает через системный trust store. Для OTLP и VictoriaLogs
  поддерживается свой CA. Plain syslog предназначен для локального стенда
  или явно настроенной тестовой сети.
