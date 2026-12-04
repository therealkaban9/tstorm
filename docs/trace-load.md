# Запуск нагрузки на tracing storage

1. Выберите OTLP endpoint и проверьте его коротким прогоном с чтением трейса из хранилища.
2. Выберите профиль и число реплик. В open-loop указывайте rate на одну реплику. Для 5 000 трейсов/с используйте пять реплик по 1 000 или один процесс с `--rate 5000`.
3. На этапе настройки проверьте счётчики scheduled/generated traces, принятых spans, пропусков и попыток отправки. Отдельно измеряйте запросы OTLP/с и время дренирования.
4. Для сравнения задержек приёмников используйте closed-loop с фиксированным числом воркеров.

## Endpoint

| Хранилище | OTLP HTTP для хостового sandbox | OTLP gRPC |
| --- | --- | --- |
| Tempo 2.x / 3.x | `http://127.0.0.1:14318/v1/traces` | `127.0.0.1:14317` |
| VictoriaTraces | `http://127.0.0.1:10428/insert/opentelemetry/v1/traces` | Пример использует HTTP |

В Kubernetes подставьте адрес сервиса приёма OTLP, например адрес Tempo
distributor или OTLP gateway. Для gRPC укажите `type: otlp_grpc` и
`endpoint: host:port` в сценарии. Для локального plaintext gRPC требуется
явное `tls: {enabled: false}`. Для TLS используются системные корни или
`tls.ca_file`. Bearer token читается из переменной через `auth.token_env`.

[Конфигурация Tempo](https://grafana.com/docs/tempo/latest/configuration/)

## Профили

| Файл в `configs/examples/trace-load` | Нагрузка одной реплики |
| --- | --- |
| `constant.yaml` | 1 000 трейсов/с в течение минуты |
| `requests.yaml` | 1 000 трейсов/с, один трейс на OTLP-запрос |
| `spike.yaml` | 200 трейсов/с, пик 1 000 на три секунды каждые 15 секунд |
| `pyramid.yaml` | Линейный подъём 200 → 1 000 за 30 секунд и спад 1 000 → 200 за 30 секунд |
| `closed-loop.yaml` | 16 воркеров, один трейс на OTLP-запрос, запуск следующего после завершения предыдущего |

В closed-loop `--workers` задаёт параллелизм аналогично `hey -c`.
`transport.max_in_flight` должен быть не меньше числа воркеров. Все
запросы используют общий долгоживущий HTTP transport или gRPC channel.
При `batch.max_items: 1` один успешный запрос соответствует одному трейсу.
Closed-loop ограничен параллелизмом и временем. Для ограничения целевого
числа трейсов/с используйте open-loop.

## Локальный запуск

```sh
make build sandbox-tempo-up
export TSTORM_TRACE_ENDPOINT=http://127.0.0.1:14318/v1/traces
export TSTORM_TRACE_NAMESPACE="$(uuidgen)"
./bin/tstorm run traces --config configs/examples/trace-load/constant.yaml --duration 10s --rate 5000
make test-tempo
make sandbox-tempo-down
```

Для Tempo 2 задайте `TSTORM_TEMPO_IMAGE_TAG=2.10.5` перед запуском sandbox.
Для VictoriaTraces используйте `make sandbox-victoriatraces-up`,
`make test-victoriatraces` и адрес из таблицы.

## Kubernetes Job

Соберите образ из корневого Dockerfile и сделайте его доступным в тестовом
кластере. Укажите его неизменяемый tag или digest в [Job](../deployments/k8s/trace-load-job.yaml).
Создайте ConfigMap и запустите Job в выбранном тестовом namespace.

```sh
kubectl -n loadtest create configmap tstorm-traces \
  --from-file=scenario.yaml=configs/examples/trace-load/constant.yaml \
  --from-literal=endpoint=http://tempo-distributor.tracing.svc:4318/v1/traces
kubectl -n loadtest create -f deployments/k8s/trace-load-job.yaml
kubectl -n loadtest logs -l job-name=tstorm-traces --prefix --max-log-requests=5
kubectl -n loadtest wait --for=condition=complete job/tstorm-traces --timeout=180s
```

Job запускает пять pods с одинаковым профилем. UID из Downward API
выделяет отдельное пространство trace ID каждому pod. Pods стартуют
независимо, поэтому пики профилей могут смещаться на время разницы старта.
При повторном запуске создайте Job с новым именем и отдельный ConfigMap,
если нужно менять параметры параллельно с активным прогоном.

Контейнер пишет JSON Lines в stderr. Стартовое событие содержит scenario,
instance, профиль, режим и workers. Итоговое событие содержит outcome,
generated traces/s, export attempts/s и счётчики доставки в spans.
Самодиагностика доступна на порту 9090 внутри pod. Этот порт не нужно
публиковать через внешний Service.

## Проверка на локальном стенде

Apple M4 Pro, Docker Desktop, 10 секунд на сценарий, 4–8 spans на трейс.
Tempo 2.10.5 и 3.1.1 прошли E2E с чтением трейса после HTTP и gRPC.
VictoriaTraces 0.13.0 прошёл E2E по HTTP.

| Сценарий | Трейсы | OTLP-запросы/с | Пропуски / отклонённые spans |
| --- | ---: | ---: | ---: |
| Tempo 3.1.1, батчи, один процесс | 50 000 | ~100 | 0 / 0 |
| VictoriaTraces 0.13.0, батчи, один процесс | 50 000 | ~100 | 0 / 0 |
| Tempo 3.1.1, один трейс на запрос | 50 000 | ~4 983 | 0 / 0 |
| Tempo 3.1.1, батчи, пять локальных процессов | 50 000 суммарно | ~496 | 0 / 0 |

Скорость в итоговом отчёте учитывает время дренирования.
Kubernetes-манифест проверен через client dry-run. Прогон пяти реплик
в Kubernetes остаётся отдельной проверкой на целевом кластере.
