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
make test-tempo
export TSTORM_TRACE_ENDPOINT=http://127.0.0.1:14318/v1/traces
export TSTORM_TRACE_NAMESPACE="$(uuidgen)"
./bin/tstorm run traces --config configs/examples/trace-load/constant.yaml --duration 10s --rate 5000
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

## Production-прогон и условия успеха

`configs/examples/trace-load/production.yaml` задаёт общий open-loop rate
5 000 трейсов/с и делит профиль на `runtime.trace_replicas: 5`.
Значение должно совпадать с `parallelism` и `completions` Job. При
масштабировании обновляйте их вместе. В этой конфигурации `--rate`
переопределяет общую цель, а минимальный порог относится к одному pod.

Пороги в `runtime.trace_checks` проверяются после дренирования.
Пример требует минимум 950 сгенерированных трейсов/с на pod, не более 1%
потерянных трейсов и не более 1% неподтверждённых spans. Игнорирование
порога задаётся отсутствием соответствующего поля. Ноль означает нулевой
допуск. Несоблюдение порога даёт ненулевой exit code и причину в stderr.
Прогресс пишется в JSON каждые пять секунд при работе планировщика.
`run_id` группирует логи одного Job, а `instance` различает pods.

При наличии Prometheus Operator подключите
[PodMonitor](../deployments/k8s/trace-load-podmonitor.yaml) в том же namespace.
Убедитесь, что Prometheus выбирает этот PodMonitor. По умолчанию он собирает
`/metrics` с каждого pod через порт `admin`.

Новые метрики `tstorm_otlp_response_seconds` и `tstorm_otlp_slot_wait_seconds`
разделяют ожидание слота и время сетевого обмена. Для HTTP последнее включает
чтение ответа, для gRPC измеряет вызов RPC. Счётчики разбиты по имени
exporter из YAML и протоколу. Подсчёт повторов ведётся отдельно. В sandbox
дашборд `tstorm sandbox` показывает p50/p95/p99, in-flight, ответы по кодам,
таймауты и ошибки очереди транспорта. Панели storage используют собственные
счётчики Tempo и VictoriaTraces и метрики CPU/RSS процесса.

Для длительной проверки измените duration в production-сценарии на 15–30
минут и задайте `activeDeadlineSeconds` Job с запасом на старт и дренирование.
Повторите с `batch.max_items: 1` для цели в OTLP-запросах/с. Сравните результаты
всех пяти pods и повторите с замедлением приёмника и SIGTERM одного pod в
тестовом namespace.

Для локальной проверки пяти процессов укажите URL и запустите
`make trace-soak-local`. По умолчанию используются 15 минут и батчи.
Для одного трейса на запрос задайте `TSTORM_TRACE_SOAK_MODE=requests`.
Для короткого smoke-прогона задайте `TSTORM_TRACE_SOAK_DURATION=20s`.
Скрипт сохраняет JSONL каждой реплики и объединённую сводку в отдельном
временном каталоге. Любой неуспешный процесс завершает Make-цель с ошибкой.

Smoke с production-порогами на локальном Tempo 3.1.1 прошёл на пяти
процессах в обоих режимах. За 20 секунд в каждом прогоне было запланировано
и сгенерировано 100 000 трейсов. С батчами выполнено 9 992 попытки OTLP,
в режиме одного трейса на запрос — 100 000. Неподтверждённых spans не было.
