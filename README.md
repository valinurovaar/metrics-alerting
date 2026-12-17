# go-musthave-metrics-tpl

Шаблон репозитория для трека «Сервер сбора метрик и алертинга».

## Начало работы

1. Склонируйте репозиторий в любую подходящую директорию на вашем компьютере.
2. В корне репозитория выполните команду `go mod init <name>` (где `<name>` — адрес вашего репозитория на GitHub без префикса `https://`) для создания модуля.

## Обновление шаблона

Чтобы иметь возможность получать обновления автотестов и других частей шаблона, выполните команду:

```
git remote add -m v2 template https://github.com/Yandex-Practicum/go-musthave-metrics-tpl.git
```

Для обновления кода автотестов выполните команду:

```
git fetch template && git checkout template/v2 .github
```

Затем добавьте полученные изменения в свой репозиторий.

## Запуск автотестов

Для успешного запуска автотестов называйте ветки `iter<number>`, где `<number>` — порядковый номер инкремента. Например, в ветке с названием `iter4` запустятся автотесты для инкрементов с первого по четвёртый.

При мёрже ветки с инкрементом в основную ветку `main` будут запускаться все автотесты.

Подробнее про локальный и автоматический запуск читайте в [README автотестов](https://github.com/Yandex-Practicum/go-autotests).

## Структура проекта

Приведённая в этом репозитории структура проекта является рекомендуемой, но не обязательной.

Это лишь пример организации кода, который поможет вам в реализации сервиса.

При необходимости можно вносить изменения в структуру проекта, использовать любые библиотеки и предпочитаемые структурные паттерны организации кода приложения, например:
- **DDD** (Domain-Driven Design)
- **Clean Architecture**
- **Hexagonal Architecture**
- **Layered Architecture**

## Бенчмарки (iter17)

Бенчмарки измеряют время (`ns/op`), объём выделений (`B/op`) и число аллокаций (`allocs/op`). Подготовка данных и создание компонентов вынесены за пределы измерений.

| Пакет | Что измеряется |
| --- | --- |
| `internal/storage` | Обновление gauge/counter, пакеты 10/100/1000 метрик, чтение одной/всех метрик, сохранение файла |
| `internal/handler` | URL/JSON/пакетные обновления, чтение значения и списка, gzip, подписанный запрос |
| `internal/agent` | JSON, gzip и отправка пакетов 32/256 метрик с подписью и без неё |
| `internal/signature` | Создание и проверка HMAC-SHA256 для одной метрики и пакета |
| `internal/audit` | Рассылка 0/1/2 наблюдателям, запись JSONL, HTTP POST |

HTTP-бенчмарки обработчиков используют настоящий маршрутизатор с `MemStorage` и приёмник ответа без накопления тела. В бенчмарках агента и HTTP-аудита транспорт читает запрос без сетевого обмена, поэтому задержка сети не входит в результат. Файловые бенчмарки выполняют настоящую запись во временный каталог.

```sh
go test ./... -run '^$' -bench . -benchmem -count=5
go test ./internal/storage -run '^$' -bench BenchmarkMemStorage -benchmem -benchtime=200ms -count=3
```

Измерения выполнены на Windows/amd64, Go 1.26.4, Intel Core i5-1135G7, `GOMAXPROCS=8`. Полный прогон всех бенчмарков: [bench-all.txt](profiles/bench-all.txt). Для сравнения хранилища сохранены [исходные результаты](profiles/bench-base.txt) и [результаты после оптимизации](profiles/bench-result.txt).

| Операция | ns/op до → после¹ | B/op до → после | allocs/op до → после |
| --- | ---: | ---: | ---: |
| Обновление существующего gauge | 1840 → 196.2 | 104 → 0 | 5 → 0 |
| Обновление существующего counter | 2955 → 180.7 | 112 → 0 | 5 → 0 |
| Обновление пакета из 100 существующих метрик | 467913 → 14562 | 10805 → 0 | 500 → 0 |
| Чтение одной метрики | 3390 → 1070 | 104 → 64 | 5 → 1 |
| Снимок 100 метрик | 130511 → 154166 | 9144 → 11944 | 204 → 204 |

¹ Медианы трёх коротких прогонов. Время заметно зависит от фоновой нагрузки; для оценки скорости на другой машине нужно повторить измерения. Нулевые аллокации обновления относятся к уже заполненному хранилищу: при добавлении новых имён map растёт и выделяет память.

## Анализ памяти с pprof

### Нагрузка и получение профилей

Команда `cmd/profile` воспроизводит нагрузку через настоящие HTTP-маршруты сервера в одном процессе, без прослушивания порта:

- 10 000 различных метрик: поровну gauge и counter;
- пять раундов обновления всех метрик пакетами по 100;
- после каждого раунда — чтение HTML-списка с gzip;
- backend `MemStorage`, журналирование через `zap.NewNop`, аудит отключён.

Частота профилирования `runtime.MemProfileRate=1` записывает каждую аллокацию. Перед снимком выполняется GC, а само хранилище удерживается через `runtime.KeepAlive`: его данные остаются живыми в профиле. В `alloc_space` входят также подготовка нагрузки, `httptest` и сериализация; `inuse_space` показывает удерживаемую память процесса в момент снимка, а не размер одной структуры. Обычные бенчмарки запускаются отдельно, без этой частоты профилирования.

```sh
# До изменения производственного кода
go run ./cmd/profile -output profiles/base.pprof -metrics 10000 -rounds 5

# После оптимизации, с теми же параметрами
go run ./cmd/profile -output profiles/result.pprof -metrics 10000 -rounds 5
```

[base.pprof](profiles/base.pprof) снят на исходном производственном коде коммита `f76c603` (iter16), с уже добавленной командой нагрузки. [result.pprof](profiles/result.pprof) снят после изменения хранилища; код нагрузки и её параметры не менялись. Для воспроизведения базового результата нужен исходный вариант хранилища: запуск текущего кода создаёт уже оптимизированный профиль.

### Исследование профиля

Использованы `top`, `list`, `peek` и `web` из поставляемого с Go `pprof`:

```sh
go tool pprof -top profiles/base.pprof
go tool pprof -top -alloc_space profiles/base.pprof
go tool pprof -top -alloc_objects profiles/base.pprof
go tool pprof -list 'copyMetric|metricKey' -alloc_objects profiles/base.pprof
go tool pprof -peek 'copyMetric|UpdateBatch' -alloc_space profiles/base.pprof
go tool pprof -web -output profiles/base.svg profiles/base.pprof
```

`web` создаёт SVG-граф; для него нужен `dot` из [Graphviz](https://graphviz.org/download/) в `PATH`. Графы сохранены [до](profiles/base.svg) и [после](profiles/result.svg) оптимизации. Текстовые отчёты: [удерживаемая память](profiles/base-top.txt), [суммарные выделения](profiles/base-alloc-top.txt), [аннотированный исходник](profiles/base-list.txt), [вызывающие и вызываемые функции](profiles/base-peek.txt). Для повторного `list` исходник должен соответствовать версии профиля; в `base-list.txt` сохранён исходный вариант до правок.

Базовый `inuse_space` показал 623.41 КиБ в `copyMetric` (37.67%), 426.62 КиБ непосредственно в `updateLocked` (25.78%) и 234.38 КиБ в `fmt.Sprintf` (14.16%). `list` обнаружил выделения структуры и отдельных чисел в `copyMetric`, а также форматирование каждого ключа. `peek` показал, что копирование вызывается и обновлением, и полным чтением. В `alloc_space` на `copyMetric` пришлось 5468.61 КиБ; остальная существенная нагрузка связана с JSON, HTML-шаблоном и буферами.

### Оптимизация

Внутреннее хранилище теперь использует составной ключ `{type, id}` и компактное значение с числами и признаками присутствия optional-полей. Обновление существующей метрики копирует только числа под блокировкой: промежуточная `model.Metrics` и указатели больше не создаются. Строки типов заменяются общими константами. Возвращаемый снимок содержит метрику и её числа в одном выделении; внешние изменения указателей не затрагивают хранилище. Для публичных строковых ключей и PostgreSQL `fmt.Sprintf` заменён конкатенацией.

Компромисс: `GetAllMetrics` заново формирует публичные строковые ключи, поэтому его `B/op` вырос. Это отражено в таблице бенчмарков. На выбранной нагрузке суммарные выделения и удерживаемая память уменьшились. Сохранены накопление счётчиков, нулевые/отсутствующие поля, формат файла и независимость снимков; эти свойства проверяются отдельными регрессионными тестами.

### Сравнение до и после

| Показатель | До, КиБ | После, КиБ | Изменение |
| --- | ---: | ---: | ---: |
| `inuse_space` — удерживаемая память | 1655.06 | 1241.84 | −413.22 (−24.97%) |
| `alloc_space` — суммарные выделения | 66671.03 | 63941.06 | −2729.97 (−4.09%) |

В `alloc_objects` число выделений уменьшилось примерно на 200 тысяч. Полные отчёты сравнения: [inuse_space](profiles/diff.txt), [alloc_space](profiles/diff-alloc.txt), [alloc_objects](profiles/diff-objects.txt). Отчёты текущего профиля: [result-top.txt](profiles/result-top.txt), [result-alloc-top.txt](profiles/result-alloc-top.txt).

Команда из задания (кавычки вокруг аргумента также подходят PowerShell):

```sh
go tool pprof -top "-diff_base=profiles/base.pprof" profiles/result.pprof
```

Полученный вывод:

```text
File: profile.exe
Build ID: C:\Users\Алина\AppData\Local\Packages\openai.codex_2p2nqsd0c76g0\AC\#!sandbox.{1cf87ed5-301b-417e-8528-2a22712225f5}\Temp\go-build572875437\b001\exe\profile.exe2026-12-07 22:50:34.6933352 +0300 +03
Type: inuse_space
Time: 2026-12-07 22:43:15 +03
Showing nodes accounting for -415.97kB, 25.13% of 1655.06kB total
Dropped 84 nodes (cum <= 8.27kB)
      flat  flat%   sum%        cum   cum%
 -623.41kB 37.67% 37.67%  -623.41kB 37.67%  metrics-alerting/internal/storage.copyMetric (inline)
     598kB 36.13%  1.54%   363.61kB 21.97%  metrics-alerting/internal/storage.(*MemStorage).updateLocked
 -234.38kB 14.16% 15.70%  -234.39kB 14.16%  fmt.Sprintf
 -156.14kB  9.43% 25.13%  -156.14kB  9.43%  reflect.unsafe_New
   -0.05kB 0.0028% 25.13%  -416.03kB 25.14%  metrics-alerting/internal/handler.(*MetricsServer).UpdateBatchHandler
   -0.03kB 0.0019% 25.14%  -156.17kB  9.44%  encoding/json.(*decodeState).literalStore
    0.03kB 0.0019% 25.13%     2.14kB  0.13%  text/template.(*state).walkRange
         0     0% 25.13%  -156.19kB  9.44%  encoding/json.(*Decoder).Decode
         0     0% 25.13%  -156.17kB  9.44%  encoding/json.(*decodeState).array
         0     0% 25.13%  -156.17kB  9.44%  encoding/json.(*decodeState).object
         0     0% 25.13%  -156.19kB  9.44%  encoding/json.(*decodeState).unmarshal
         0     0% 25.13%  -156.17kB  9.44%  encoding/json.(*decodeState).value
         0     0% 25.13%  -156.14kB  9.43%  encoding/json.indirect
         0     0% 25.13%  -413.90kB 25.01%  github.com/go-chi/chi/v5.(*Mux).ServeHTTP
         0     0% 25.13%  -413.91kB 25.01%  github.com/go-chi/chi/v5.(*Mux).routeHTTP
         0     0% 25.13%     2.14kB  0.13%  html/template.(*Template).Execute
         0     0% 25.13%  -413.59kB 24.99%  main.main
         0     0% 25.13%  -413.70kB 25.00%  main.workload
         0     0% 25.13%     2.12kB  0.13%  metrics-alerting/internal/handler.(*MetricsServer).ListHandler
         0     0% 25.13%  -413.91kB 25.01%  metrics-alerting/internal/handler.(*MetricsServer).Routes.LoggingMiddleware.func2.1
         0     0% 25.13%  -413.91kB 25.01%  metrics-alerting/internal/handler.GzipMiddleware.func1
         0     0% 25.13%  -259.80kB 15.70%  metrics-alerting/internal/storage.(*MemStorage).UpdateBatch
         0     0% 25.13%  -234.39kB 14.16%  metrics-alerting/internal/storage.metricKey (inline)
         0     0% 25.13%  -413.91kB 25.01%  net/http.HandlerFunc.ServeHTTP
         0     0% 25.13%  -156.14kB  9.43%  reflect.New
         0     0% 25.13%     4.98kB   0.3%  runtime.(*gcControllerState).enlistWorker
         0     0% 25.13%     4.98kB   0.3%  runtime.gcBgMarkWorker.func2
         0     0% 25.13%     4.98kB   0.3%  runtime.gcDrain
         0     0% 25.13%     4.98kB   0.3%  runtime.gcDrainMarkWorkerIdle (inline)
         0     0% 25.13%  -413.59kB 24.99%  runtime.main
         0     0% 25.13%    -4.98kB   0.3%  runtime.mcall
         0     0% 25.13%    -4.98kB   0.3%  runtime.park_m
         0     0% 25.13%    -4.98kB   0.3%  runtime.resetspinning
         0     0% 25.13%    -4.98kB   0.3%  runtime.schedule
         0     0% 25.13%     4.98kB   0.3%  runtime.systemstack
         0     0% 25.13%     2.14kB  0.13%  text/template.(*Template).Execute (inline)
         0     0% 25.13%     2.14kB  0.13%  text/template.(*Template).execute
         0     0% 25.13%     2.14kB  0.13%  text/template.(*state).walk
         0     0% 25.13%     2.11kB  0.13%  text/template.(*state).walkRange.func2
```

Отрицательные значения означают уменьшение потребления относительно базы. Строка `Showing nodes` суммирует показанные функции; небольшие узлы отфильтрованы, поэтому она отличается от разности полных итогов в таблице.

Для отдельных видов измерений:

```sh
go tool pprof -top -alloc_space "-diff_base=profiles/base.pprof" profiles/result.pprof
go tool pprof -top -alloc_objects "-diff_base=profiles/base.pprof" profiles/result.pprof
```

Проверки после изменений: `go test ./...`, `go test -race ./...`, `go vet ./...`; все завершились успешно. На Windows для `-race` с GCC может потребоваться `GOTMPDIR` без кириллицы в пути.

## Статический анализ

Команда `cmd/staticlint` объединяет 35 стандартных проверок `go vet`, все 95 анализаторов `SA` из Staticcheck, проверки `S1000`, `ST1005`, `QF1006`, публичные анализаторы `bodyclose`, `nilerr` и собственную проверку `noexit`.

```sh
go run ./cmd/staticlint ./...
go run ./cmd/staticlint help noexit
go doc -all ./cmd/staticlint
go doc ./cmd/staticlint/noexit
```

Все проверки включены по умолчанию, включая анализ тестовых пакетов. `noexit` запрещает прямые вызовы `os.Exit` в `func main` пакета `main` и учитывает псевдонимы импортов и затенение имён. Полный каталог анализаторов и правила запуска приведены в документации `godoc` команды.

## Покрытие тестами

Для измерения суммарного покрытия всех пакетов проекта, включая команды:

```sh
go test ./... -coverprofile coverage.out
go tool cover -func coverage.out
```

Строка `total` показывает долю выполненных операторов по всему проекту; требуемый минимум — 55%. Каталог `testdata` содержит примеры для тестирования анализатора и автоматически исключается из списка пакетов `./...`.

## Генерация методов Reset

Утилита `cmd/reset` находит структуры с комментарием `// generate:reset` и создаёт методы `Reset()` в одном файле `reset.gen.go` на пакет. Запуск из корня модуля:

```sh
go run ./cmd/reset
go doc ./cmd/reset
```

Для другой корневой директории используйте `go run ./cmd/reset -dir /path/to/module`. Пакеты выбираются по правилам Go `./...` с учётом текущей платформы и build tags; тестовые файлы, `vendor`, `testdata`, скрытые директории и вложенные модули не сканируются.

Пример объявления:

```go
// generate:reset
type Batch struct {
    Count int
    Names []string
    Tags  map[string]string
    Child *Batch
}
```

Примитивы сбрасываются в нулевые значения, слайсы обрезаются до нулевой длины с сохранением ёмкости, а мапы очищаются через `clear`. Указатели сохраняют адреса: их ненулевые значения сбрасываются рекурсивно. Вложенные структуры с методом `Reset()` вызывают его; структуры без такого метода получают нулевое значение. Получатель метода может быть `nil`. Повторная генерация обновляет собственные файлы генератора и даёт тот же результат, если исходники не менялись.

Поля обобщённых структур с типом-параметром следуют тем же правилам для фактического типа: для них генератор добавляет приватный reflection-помощник. Для полей с конкретным типом генерируется прямой код без reflection.

В проекте аннотирована структура `internal/model.Metrics`; её метод находится в `internal/model/reset.gen.go`. После изменения полей аннотированных структур запустите генератор ещё раз. Полные правила, ограничения и обработка остальных видов полей описаны в `godoc` команды.

Перед записью или удалением `reset.gen.go` генератор проверяет типы всех итоговых файлов вместе. Если отрисовка или проверка завершилась ошибкой, прежние файлы сохраняются. Нулевые значения вложенных типов получаются через вывод типа в generic-помощнике, поэтому генератор может работать и с закрытыми типами элементов экспортированных массивов из других пакетов.

## Пул переиспользуемых объектов

Пакет `pkg/pool` предоставляет `Pool[T]` на основе `sync.Pool`. Тип `T` должен иметь метод `Reset()`. Конструктор принимает фабрику новых объектов; `Get()` получает объект, а `Put()` сначала сбрасывает его состояние и затем возвращает в пул.

```go
metrics := pool.New(func() *model.Metrics {
    return &model.Metrics{}
})
metric := metrics.Get()
metric.ID = "Alloc"
metrics.Put(metric)
```

Здесь используются импорты `metrics-alerting/pkg/pool` и `metrics-alerting/internal/model`. После `Put` объект и его поля больше нельзя использовать до следующего получения из пула. Методы пула допускают параллельные вызовы, а фабрика должна создавать независимые объекты и быть безопасной при одновременных вызовах. Runtime может очищать `sync.Pool`, поэтому повторное получение того же экземпляра не гарантируется. Документация API: `go doc ./pkg/pool`.

## Информация о сборке

Сервер и агент при запуске выводят в stdout версию, дату сборки и коммит. Если значение не задано, для него выводится `N/A`:

```text
Build version: N/A
Build date: N/A
Build commit: N/A
```

Значения глобальных переменных `buildVersion`, `buildDate` и `buildCommit` каждого приложения можно передать при сборке через флаг линкера `-X`:

```sh
go build -ldflags "-X main.buildVersion=v1.0.0 -X main.buildDate=2026-12-16T12:00:00Z -X main.buildCommit=abc1234" ./cmd/server
```

Для агента используйте ту же команду с путём `./cmd/agent`. Передаются только нужные значения: остальные независимо получат `N/A`. Информация печатается перед разбором флагов и инициализацией приложения, в том числе при запуске с `-h`.

## Шифрование сообщений агента

Флаг `-crypto-key` или переменная окружения `CRYPTO_KEY` задаёт путь к PEM-файлу: агенту нужен публичный RSA-ключ, серверу — соответствующий приватный. Непустая переменная окружения имеет приоритет над флагом. Ключи загружаются один раз при старте; недоступный файл, неподдерживаемый формат или неверный тип ключа приводят к завершению приложения с ошибкой.

Поддерживаются RSA-ключи от 2048 бит: публичные в форматах PKIX (`PUBLIC KEY`) и PKCS #1 (`RSA PUBLIC KEY`), приватные в форматах PKCS #8 (`PRIVATE KEY`) и PKCS #1 (`RSA PRIVATE KEY`). PEM-файл должен содержать один ключ без парольного шифрования.

Пример создания пары ключей с OpenSSL в PowerShell:

```powershell
New-Item -ItemType Directory -Force .cache/crypto | Out-Null
openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:2048 -out .cache/crypto/private.pem
openssl pkey -in .cache/crypto/private.pem -pubout -out .cache/crypto/public.pem
```

Запустите сервер и агент в разных терминалах:

```sh
go run ./cmd/server -crypto-key .cache/crypto/private.pem
go run ./cmd/agent -crypto-key .cache/crypto/public.pem
```

Каталог `.cache` исключён из Git. Приватный ключ используется только сервером. Вместо флага можно задать `$env:CRYPTO_KEY = ".cache/crypto/public.pem"` в терминале агента, а в терминале сервера — путь к приватному ключу.

Агент сначала сжимает JSON через gzip, затем шифрует тело AES-256-GCM. Для каждой попытки отправки создаются новый AES-ключ и случайный nonce; AES-ключ шифруется RSA-OAEP с SHA-256. Это позволяет отправлять пакеты, размер которых превышает ограничение одного RSA-блока. Зашифрованные запросы помечаются `X-Encrypted: rsa-oaep-aes-256-gcm`.

Если задан `-k` / `KEY`, HMAC рассчитывается по зашифрованному телу. Сервер проверяет HMAC, расшифровывает сообщение и только затем распаковывает gzip и обрабатывает JSON. Повреждённое сообщение, неизвестная схема шифрования или отсутствие подходящего приватного ключа дают HTTP 400 без изменения метрик. При ошибке шифрования агент не отправляет открытый текст.

Без `-crypto-key` / `CRYPTO_KEY` сохраняется прежний режим работы. Сервер с приватным ключом также принимает обычные запросы без `X-Encrypted`, включая чтение метрик. Ответы сервера не шифруются этим механизмом. Формат конверта и API описаны в `go doc ./internal/encryption`.
