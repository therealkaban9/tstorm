# Go для генератора нагрузки

Цель — максимальный устойчивый RPS при заданном сценарии и бюджете CPU и памяти. Для генерации строк измеряем также строк/с и байт/с.

## Воркеры и темп

- Запускайте фиксированное число долгоживущих воркеров. Для генерации строк начните с `GOMAXPROCS` и подберите число по бенчмарку. Для TCP/HTTP подбирайте параллелизм серией прогонов. Начальная оценка числа запросов в работе — целевой RPS × среднее время запроса в секундах.
- Храните буферы, генератор псевдослучайных чисел и счётчики в воркере. Сводите метрики периодически. Ограничивайте очереди, отслеживайте их заполнение и учитывайте потери. Детальную трассировку и логирование включайте выборочно.
- Для замера потолка предусмотрите режим без ожидания лимитера. Для заданного RPS планируйте старты независимо от завершения запросов, измеряйте опоздания и пропуски при насыщении. Переиспользуйте таймер планировщика и учитывайте отмену контекста при ожидании.

### Настройка параллелизма и расписания

1. При 20 000 RPS и среднем времени операции 5 мс начальная оценка — 100 запросов в работе. Для синхронного HTTP-воркера, который ждёт ответ перед следующей отправкой, это примерно 100 воркеров. Поднимайте параллелизм ступенями и сравнивайте успешный RPS, p99 и CPU генератора на каждой ступени.
2. При профиле с заданным RPS храните плановое время старта. Измеряйте задержку в очереди от планового времени до фактического старта, а время запроса — от старта до завершения. Считайте просроченные или пропущенные старты отдельно, чтобы отчёт показывал, какой объём нагрузки реально получил сервер.
3. Задайте предел длины очереди и допустимого опоздания. Если воркер освободился слишком поздно, учитывайте пропуск по выбранной политике. Для разрешённых всплесков задайте отдельный предел размера серии. Останавливайте приём новой работы по отмене контекста и дожидайтесь завершения воркеров в пределах дедлайна.
4. Для метрик начните с локальных счётчиков и гистограмм с фиксированными границами. При сводке суммируйте корзины и вычисляйте p99 по общей гистограмме. Используйте ограниченный набор имён сценариев и кодов ошибок, чтобы память отчёта сохраняла предсказуемый размер.

## TCP и HTTP

- TCP. Переиспользуйте соединение и буфер чтения внутри воркера. Задавайте дедлайны на чтение и запись. Читайте по правилам протокола, например через `io.ReadFull` для кадра фиксированной длины. При потере границ кадра пересоздавайте соединение. Считайте завершённые операции протокола и байты, поскольку TCP передаёт поток.
- HTTP. Переиспользуйте `http.Client` и `http.Transport`, настройте таймауты и пул соединений под параллелизм и число хостов. Используйте отдельное тело запроса для каждой отправки поверх общих неизменяемых байтов. Читайте тело ответа до EOF в пределах таймаута и закрывайте его, чтобы HTTP/1.1 мог переиспользовать соединение. Если содержимое не нужно, читайте в `io.Discard`. Учитывайте ошибки чтения.

### Практические настройки

- **TCP.** При схеме «запрос — ответ» закрепите соединение за воркером. Для кадров переменной длины сначала читайте заголовок, проверяйте заявленную длину и затем вычитывайте тело в рабочий буфер. Обрабатывайте частичные записи и ошибки, учитывая уже отправленные байты. Повтор всей операции допустим, только если это разрешено сценарием и протоколом. Считайте ошибки подключения, записи и чтения отдельно.
- **HTTP/1.1.** Для стабильного пула настройте `MaxIdleConnsPerHost` под число соединений, которые стоит сохранять для каждого хоста, и `MaxIdleConns` под общий бюджет. При необходимости ограничьте общее число соединений с одним хостом через `MaxConnsPerHost`. Для HTTP/2 подбирайте параллелизм отдельно, поскольку одно соединение обслуживает несколько потоков.
- **HTTP-профиль.** Фиксируйте в параметрах прогона версию HTTP, повторное использование соединений, TLS, сжатие и политику редиректов. Измеряйте нагрузку с новыми соединениями отдельным прогоном. Так видно, сколько генератор тратит на установку TCP и TLS и сколько запросов успевает обслужить на прогретом пуле.
- **Объём трафика.** Указывайте типичный размер запроса и ответа, долю ошибок и байт/с в обоих направлениях. При насыщении сети рост числа воркеров увеличивает число операций в работе и может поднять p99 при том же RPS.

## Генерация строк

- Подготовьте постоянные части и повторяемые payload до старта. Для нескольких фрагментов используйте `+`, для готового среза с разделителем — `strings.Join`, для сборки строки в цикле — `strings.Builder` с `Grow` по ожидаемому размеру в байтах.
- Если получатель принимает байты, собирайте payload через `append` в заранее выделенный `[]byte` воркера. Сбрасывайте длину через `buf[:0]` после завершения потребления. Числа добавляйте через `strconv.AppendInt` и аналогичные функции. Избегайте `fmt.Sprintf`, наращивания строки через `+=` в цикле и цепочек преобразований `string ↔ []byte` в горячем пути.

### Буферы и переменные поля

- Держите неизменяемые префиксы, суффиксы и готовые варианты payload в общей памяти. Кодируйте переменные поля непосредственно в буфер, соблюдая экранирование формата. Подбирайте начальную ёмкость по типичным размерам. Для редких крупных сообщений задайте максимальную ёмкость, которую воркер сохраняет между операциями.
- При синхронной передаче сбрасывайте рабочий буфер после того, как потребитель закончил чтение. Для передачи через канал отдавайте владение буфером получателю и возвращайте его после обработки либо копируйте данные. Учитывайте также повторное чтение тела HTTP-запроса, если клиенту разрешены редиректы или повторы.
- Для воспроизводимых сценариев задавайте seed каждому воркеру. Прогоняйте бенчмарки отдельно для заранее подготовленных payload и для payload с уникальными значениями, чтобы видеть цену генерации данных.

## Что взять из локальных репозиториев

- **hey** (`requester/requester.go`). Общий HTTP-транспорт и фиксированные воркеры, клонирование запроса с отдельным reader и вычитывание ответа. При настройке темпа учитывайте, что `-q` задаёт QPS на воркер.
- **boomer** (`_examples/tcp/client.go`, `stats.go`). Долгоживущее TCP-соединение с дедлайнами и отдельная горутина для агрегации метрик с периодическим отчётом. Накладывайте лимит на каждую операцию, если воркер выполняет несколько операций в одном вызове задачи.
- **pandora** (`core/coreutil/waiter.go`, `core/provider/queue.go`, `core/aggregator/netsample/phout.go`). Ленивое создание и переиспользование таймера, ограниченная очередь готовых payload и буферизованный вывод результатов с периодическим flush. Пул объектов имеет смысл при подтверждённых профилем аллокациях.
- **jennifer** (`README.md`, `jen/file.go`). Библиотека генерирует Go-код через `Render(io.Writer)`. Если для нагрузки нужны сгенерированные шаблоны, рендерите их один раз при подготовке и переиспользуйте готовый результат.

## Проверка

Замеряйте генерацию отдельно через `go test -bench=. -benchmem` на типовых размерах payload и при рабочем параллелизме. В сквозном тесте после прогрева сравнивайте заданный, фактический и успешный RPS, p99, ошибки, CPU, RSS и нагрузку на сеть. Ищите узкие места CPU и аллокаций через `pprof`.

1. В микробенчмарке измеряйте `ns/op`, `B/op`, `allocs/op` и скорость в байтах/с через `b.SetBytes`. Проверьте одиночный и параллельный режимы. В параллельном режиме выделяйте состояние на участника бенчмарка за пределами цикла операций.
2. В сквозном прогоне фиксируйте версию Go, лимит CPU, размеры payload, протокол и настройки воркеров. Меняйте один параметр за раз и повторяйте прогоны с одинаковым прогревом. Для оценки эффективности полезно сравнить CPU-секунды генератора на миллион успешных операций.
3. Чтобы оценить потолок самого генератора, используйте простой приёмник и наблюдайте CPU, сеть и очереди с обеих сторон. Если RPS упёрся в приёмник или сетевой канал, сначала снимите это ограничение для замера генератора. Отдельно измеряйте сценарий с реальным сервером.
4. Снимайте профили на устойчивой ступени нагрузки. При высоком CPU начните с CPU-профиля, при частом GC изучите профиль аллокаций, при простое воркеров проверьте ожидания на каналах и блокировках.

Материалы проекта по [строкам](../0001-golang-srings.md), [Builder](../0002-golang-strings.md), [предвыделению памяти](../0003-golang-strings.md), [параллелизму](../0004-golang-parrllelism.md) и [профилированию](../0005-golang-performance.md).

## Примеры кода

Фрагменты используют Go 1.23+ и стандартную библиотеку. Каждая функция ниже иллюстрирует отдельную часть генератора.

### Воркеры, расчёт параллелизма и завершение

Для CPU-нагрузки начните с `runtime.GOMAXPROCS(0)`. Сетевой сценарий начните с `initialWorkers(20_000, 5*time.Millisecond)`. Передайте фабрике `newStep` создание локального буфера, RNG и счётчиков. В ограниченном режиме шаг ждёт задание из очереди, в режиме замера потолка сразу выполняет операцию. Шаг должен учитывать отмену сам, включая ожидание очереди и сетевой ввод-вывод.

```go
func initialWorkers(rps float64, mean time.Duration) int {
	return max(1, int(math.Ceil(rps*mean.Seconds())))
}

func startWorkers(ctx context.Context, n int, newStep func(int) func(context.Context) bool) <-chan struct{} {
	var wg sync.WaitGroup
	for id := 0; id < n; id++ {
		step := newStep(id)
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				if !step(ctx) {
					return
				}
			}
		}()
	}

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	return done
}

func waitWorkers(done <-chan struct{}, grace time.Duration) error {
	timer := time.NewTimer(grace)
	defer timer.Stop()
	select {
	case <-done:
		return nil
	case <-timer.C:
		return context.DeadlineExceeded
	}
}
```

Сначала отмените контекст запуска, затем вызовите `waitWorkers`. Возвращённая ошибка означает, что часть воркеров ещё работает.

### Заданный RPS, очередь и опоздания

Очередь создаётся через `make(chan time.Time, queueSize)`. Планировщик пропускает просроченные интервалы, поэтому после паузы не отправляет накопившиеся запросы серией. Он один владеет очередью на запись и закрывает её при выходе. Интервал округляется до наносекунд. Для профилей, где это округление существенно, используйте расписание с компенсацией дробной части.

```go
func schedule(ctx context.Context, jobs chan<- time.Time, interval time.Duration) (missed uint64) {
	defer close(jobs)
	if interval <= 0 {
		panic("schedule interval must be positive")
	}

	timer := time.NewTimer(0)
	defer timer.Stop()
	next := time.Now()

	for {
		select {
		case <-ctx.Done():
			return missed
		case <-timer.C:
		}

		// После паузы пропускаем целые интервалы, сохраняя исходный темп.
		overdue := max(int64(0), int64(time.Since(next)/interval))
		missed += uint64(overdue)
		next = next.Add(time.Duration(overdue) * interval)

		select {
		case <-ctx.Done():
			return missed
		case jobs <- next:
		default:
			missed++
		}

		next = next.Add(interval)
		timer.Reset(time.Until(next))
	}
}

func runScheduled(ctx context.Context, jobs <-chan time.Time, maxLag time.Duration,
	fire func(context.Context) error, record func(queue, elapsed time.Duration, err error),
	skip func()) bool {
	select {
	case <-ctx.Done():
		return false
	case planned, ok := <-jobs:
		if !ok || ctx.Err() != nil {
			return false
		}
		start := time.Now()
		queue := start.Sub(planned)
		if queue > maxLag {
			skip()
			return true
		}
		err := fire(ctx)
		record(queue, time.Since(start), err)
		return true
	}
}
```

Вызывайте `runScheduled` в цикле до `false`. Суммируйте пропуски планировщика и воркеров. Глубину очереди `len(jobs)` снимайте периодически. Если профиль допускает всплески, ограничьте число стартов за один проход планировщика.

### Локальные метрики, сводка и выборочная трассировка

Воркер записывает результаты в свой экземпляр гистограммы. Раз в пакет он может опубликовать копию массива в ограниченную очередь и обнулить локальный массив только после успешной передачи. При остановке передайте остаток, пока сборщик принимает данные. Отдельные гистограммы нужны для времени в очереди и времени операции.

```go
var latencyBounds = [...]time.Duration{
	time.Millisecond, 5 * time.Millisecond, 10 * time.Millisecond,
	50 * time.Millisecond, 100 * time.Millisecond, time.Second,
}

type histogram [len(latencyBounds) + 1]uint64

func (h *histogram) observe(elapsed time.Duration) {
	for i, upper := range latencyBounds {
		if elapsed <= upper {
			h[i]++
			return
		}
	}
	h[len(latencyBounds)]++
}

func (h *histogram) merge(batch histogram) {
	for i, count := range batch {
		h[i] += count
	}
}

func (h *histogram) publish(out chan<- histogram) bool {
	select {
	case out <- *h:
		*h = histogram{}
		return true
	default:
		return false
	}
}

func (h histogram) p99() (upper time.Duration, found bool) {
	var total, count uint64
	for _, n := range h {
		total += n
	}
	if total == 0 {
		return 0, false
	}
	rank := total - total/100
	for i, bound := range latencyBounds {
		count += h[i]
		if count >= rank {
			return bound, true
		}
	}
	return 0, false // p99 выше последней заданной границы
}

func traceRequest(req *http.Request, requestID, every uint64, onConn func(bool)) *http.Request {
	if every == 0 || requestID%every != 0 {
		return req
	}
	trace := &httptrace.ClientTrace{
		GotConn: func(info httptrace.GotConnInfo) { onConn(info.Reused) },
	}
	return req.WithContext(httptrace.WithClientTrace(req.Context(), trace))
}
```

В метриках группируйте ошибки по фиксированным типам вроде `dial`, `write`, `read` и `timeout`. Обработчик трассировки должен быть безопасен для конкурентных вызовов.

### TCP-соединение, кадры и дедлайны

В примере каждый кадр начинается с длины тела в четырёх байтах big-endian. Воркер хранит сокет и буфер; `dialer.Timeout` задаётся при создании `net.Dialer`. Счётчики байтов учитывают частично выполненные операции. Ошибка закрывает сокет, следующий вызов подключится снова. Отмена во время обмена ограничена заданным дедлайном.

```go
type tcpWorker struct {
	dialer net.Dialer
	addr   string
	conn   net.Conn
	buf    []byte
}

func (w *tcpWorker) close() {
	if w.conn != nil {
		_ = w.conn.Close()
		w.conn = nil
	}
}

func (w *tcpWorker) exchange(ctx context.Context, frame []byte,
	timeout time.Duration) (out, in int, err error) {
	if err := ctx.Err(); err != nil {
		return 0, 0, err
	}
	if w.conn == nil {
		w.conn, err = w.dialer.DialContext(ctx, "tcp", w.addr)
		if err != nil {
			return 0, 0, fmt.Errorf("dial: %w", err)
		}
	}
	defer func() {
		if err != nil {
			w.close()
		}
	}()

	deadline := time.Now().Add(timeout)
	if limit, ok := ctx.Deadline(); ok && limit.Before(deadline) {
		deadline = limit
	}
	if err := w.conn.SetDeadline(deadline); err != nil {
		return 0, 0, fmt.Errorf("deadline: %w", err)
	}
	for out < len(frame) {
		n, writeErr := w.conn.Write(frame[out:])
		out += n
		if writeErr != nil {
			return out, 0, fmt.Errorf("write: %w", writeErr)
		}
		if n == 0 {
			return out, 0, io.ErrShortWrite
		}
	}

	var header [4]byte
	in, err = io.ReadFull(w.conn, header[:])
	if err != nil {
		return out, in, fmt.Errorf("read header: %w", err)
	}
	length := binary.BigEndian.Uint32(header[:])
	if uint64(length) > uint64(len(w.buf)) {
		return out, in, fmt.Errorf("frame too large: %d bytes", length)
	}
	n, err := io.ReadFull(w.conn, w.buf[:int(length)])
	if err != nil {
		return out, in + n, fmt.Errorf("read body: %w", err)
	}
	return out, in + n, nil
}
```

Успешная операция засчитывается после чтения полного ответа и проверки результата, если её требует протокол. Для фиксированного кадра достаточно одного `io.ReadFull` на срезе нужной длины. При завершении воркера вызовите `defer worker.close()`.

### HTTP-транспорт, тела запросов и объём трафика

Один клиент на прогон. `preferHTTP2` разрешает HTTP/2 при согласовании по TLS. Фактический протокол берите из `resp.Proto`. Вызывайте `client.CloseIdleConnections()` после завершения воркеров. Параметр `keepAlive` используйте для отдельных прогонов с прогретыми и новыми соединениями.

```go
func httpClient(perHost, totalIdle int, preferHTTP2, keepAlive, compress bool) *http.Client {
	transport := &http.Transport{
		DialContext:         (&net.Dialer{Timeout: time.Second}).DialContext,
		TLSHandshakeTimeout: time.Second,
		IdleConnTimeout:     30 * time.Second,
		MaxIdleConnsPerHost: perHost,
		MaxIdleConns:        totalIdle,
		MaxConnsPerHost:     perHost,
		ForceAttemptHTTP2:   preferHTTP2,
		DisableKeepAlives:   !keepAlive,
		DisableCompression:  !compress,
	}
	return &http.Client{
		Transport: transport,
		Timeout:   3 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func sendHTTP(ctx context.Context, client *http.Client, target string, payload []byte) (
	status int, protocol string, bodyBytes int64, err error,
) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(payload))
	if err != nil {
		return 0, "", 0, err
	}

	resp, err := client.Do(req)
	if err != nil {
		return 0, "", 0, err
	}
	bodyBytes, readErr := io.Copy(io.Discard, resp.Body)
	closeErr := resp.Body.Close()
	return resp.StatusCode, resp.Proto, bodyBytes, errors.Join(readErr, closeErr)
}
```

`bytes.NewReader` даёт отдельную позицию чтения на запрос. Клиент может повторно открыть тело через `GetBody`, поэтому общий payload должен оставаться неизменяемым. `len(payload)` — размер тела запроса, `bodyBytes` — прочитанный размер тела ответа. При автоматической распаковке он относится к распакованным данным. Для скорости трафика на сетевом интерфейсе используйте дельты интерфейсных счётчиков.

### Сборка строк, кодирование и владение буфером

```go
func shortLine(key, value string) string {
	return key + "=" + value
}

func csvColumns(escapedFields []string) string {
	return strings.Join(escapedFields, ",")
}

func lines(parts []string) string {
	var size int
	for _, part := range parts {
		size += len(part) + 1
	}
	var b strings.Builder
	b.Grow(size)
	for _, part := range parts {
		b.WriteString(part)
		b.WriteByte('\n')
	}
	return b.String()
}

func encodeMetric(buf []byte, id int64, label string) []byte {
	buf = append(buf[:0], "requests_total{id=\""...)
	buf = strconv.AppendInt(buf, id, 10)
	buf = append(buf, "\",worker=\""...)
	for i := 0; i < len(label); i++ {
		switch label[i] {
		case '\\', '"':
			buf = append(buf, '\\', label[i])
		case '\n':
			buf = append(buf, '\\', 'n')
		default:
			buf = append(buf, label[i])
		}
	}
	return append(buf, "\"} 1\n"...)
}

func resetBuffer(buf []byte, retainLimit int) []byte {
	if cap(buf) > retainLimit {
		return nil
	}
	return buf[:0]
}

func enqueueCopy(ctx context.Context, out chan<- []byte, buf []byte) error {
	payload := bytes.Clone(buf)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case out <- payload:
		return nil
	}
}

func workerRand(seed int64, workerID int) *rand.Rand {
	return rand.New(rand.NewSource(seed + int64(workerID)))
}
```

`encodeMetric` принимает UTF-8-значение метки и экранирует его для текстового формата Prometheus. Для синхронной записи сбрасывайте буфер после возврата `Write`. После успешного `enqueueCopy` воркер может сразу использовать свой буфер, потому что получатель владеет копией. Для транспорта без копирования передавайте сам буфер и возвращайте его через отдельную ограниченную очередь после завершения потребления.

### Применение приёмов из локальных репозиториев

- **hey.** Используйте `httpClient` и `sendHTTP` из примера выше. Если лимит задаётся на воркер, распределите общий лимит через `totalRPS / float64(workers)`. Для общего профиля используйте одну очередь `schedule`.
- **boomer.** Переиспользуйте `tcpWorker` внутри долгоживущего воркера. Для лимита на операцию вызывайте `runScheduled` перед каждым обменом; его `fire` делает один `exchange`. Метрики сводите через `histogram.merge`.
- **pandora.** Используйте ограниченную очередь и таймер из `schedule`. Пример ниже выводит агрегированные строки с периодическим flush; завершите работу строк закрытием канала после публикации последней сводки.
- **jennifer.** Для экземпляра `file` вызовите `preparePayload(file.Render)`. Полученный срез можно разделять между воркерами при условии его неизменяемости.

```go
func writeReports(dst io.Writer, rows <-chan string, interval time.Duration) error {
	buf := bufio.NewWriterSize(dst, 64<<10)
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		select {
		case row, ok := <-rows:
			if !ok {
				return buf.Flush()
			}
			if _, err := buf.WriteString(row); err != nil {
				return err
			}
		case <-tick.C:
			if err := buf.Flush(); err != nil {
				return err
			}
		}
	}
}

func preparePayload(render func(io.Writer) error) ([]byte, error) {
	var buf bytes.Buffer
	if err := render(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
```

Для передачи payload без копирования можно взять `*bytes.Buffer` из пула, передать его через ограниченный канал и вернуть после обработки. Используйте этот вариант, когда профиль показывает заметные аллокации на стыке воркеров. После успешной отправки буфер возвращает получатель, после отмены ожидания — отправитель.

```go
var payloadPool = sync.Pool{
	New: func() any { return bytes.NewBuffer(make([]byte, 0, 512)) },
}

func releasePayload(buf *bytes.Buffer) {
	if buf.Cap() <= 64<<10 {
		buf.Reset()
		payloadPool.Put(buf)
	}
}

func enqueueOwned(ctx context.Context, out chan<- *bytes.Buffer, buf *bytes.Buffer) error {
	select {
	case out <- buf:
		return nil
	case <-ctx.Done():
		releasePayload(buf)
		return ctx.Err()
	}
}
```

### Бенчмарки, контрольный приёмник и профили

В микробенчмарке заранее подготовленный payload сравнивается с генерацией payload того же размера. Уникальные идентификаторы раздаются диапазонами: общая атомарная операция приходится на пакет. `bytes.Buffer` представляет потребителя, который копирует данные в свой буфер.

```go
func BenchmarkPayload(b *testing.B) {
	for _, generate := range []bool{false, true} {
		name := "prepared"
		if generate {
			name = "unique"
		}
		b.Run(name, func(b *testing.B) {
			const firstID = int64(1_000_000_000_000)
			const batch = 1024
			prepared := encodeMetric(nil, firstID, "example")
			b.SetBytes(int64(len(prepared)))
			b.ReportAllocs()
			var next atomic.Int64
			next.Store(firstID)
			b.RunParallel(func(pb *testing.PB) {
				var dst bytes.Buffer
				buf := make([]byte, 0, len(prepared))
				var id, end int64
				for pb.Next() {
					payload := prepared
					if generate {
						if id == end {
							end = next.Add(batch)
							id = end - batch
						}
						buf = encodeMetric(buf, id, "example")
						id++
						payload = buf
					}
					dst.Reset()
					dst.Write(payload)
				}
				runtime.KeepAlive(&dst)
			})
		})
	}
}

func discardHTTP(w http.ResponseWriter, r *http.Request) {
	if _, err := io.Copy(io.Discard, r.Body); err != nil {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func cpuSecondsPerMillion(cpuSeconds float64, successes uint64) (float64, bool) {
	if successes == 0 {
		return 0, false
	}
	return cpuSeconds * 1_000_000 / float64(successes), true
}
```

```sh
go version
go test -run='^$' -bench=BenchmarkPayload -benchmem -cpu=1,2,4,8 -count=5
go test -run='^$' -bench=BenchmarkPayload -benchtime=5s -cpuprofile=/tmp/generator-cpu.pprof -o /tmp/generator-bench.test
go tool pprof -top /tmp/generator-bench.test /tmp/generator-cpu.pprof
go test -run='^$' -bench=BenchmarkPayload -memprofile=/tmp/generator-mem.pprof -o /tmp/generator-bench.test
go tool pprof -top -alloc_space /tmp/generator-bench.test /tmp/generator-mem.pprof
```

Для сквозного теста зарегистрируйте `discardHTTP` на отдельном приёмнике с сетевыми дедлайнами. После прогрева за один интервал снимайте дельты CPU-времени, сетевых байтов и счётчиков запросов. Прогоняйте тот же профиль на реальном сервере и сохраняйте параметры вместе с результатом.

Если сквозной тест оформлен как Go-бенчмарк, снимите профиль блокировок отдельным прогоном:

```sh
go test -run='^$' -bench='^BenchmarkEndToEnd$' -benchtime=10s -blockprofile=/tmp/generator-block.pprof -o /tmp/generator-e2e.test
go tool pprof -top /tmp/generator-e2e.test /tmp/generator-block.pprof
```
