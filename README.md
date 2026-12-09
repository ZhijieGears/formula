# formula

照 Microsoft Excel 重算公式：Excel 工作簿（xlsx、xlsm、xltx、xltm）里的公式、请求里给的单元格，或把单元格叠在工作簿上再算；给出每个公式单元格的值、动态数组溢出的范围、循环引用，以及公式用到而本 Gear 算不了的函数，要时连同写回了新值的工作簿。公式按文件格式里的写法（英文函数名、逗号分隔参数，与区域设置无关）。它算的是工作簿里带来的表格公式，**不是业务规则的表达式引擎**：业务里的条件由 launchpad 的规则书定，Gear 的条件判断不写表达式（launchpad `docs/platform/gears.md` 1.1 节）。

## 操作

| 操作 | 路径 | 做什么 |
| --- | --- | --- |
| `calculate` | `/calculate` | 一批工作簿（文件、单元格或两者），每个重算全部公式，给出 `outputs` 要的单元格（默认全部公式单元格与溢出的单元格） |

数字怎样写（15 位有效数字）、日期系统（1900 带 1900-02-29 的错，1904）、循环引用与迭代、动态数组与 `#SPILL!`、文件的限额写在契约的 `info.description`。

**自己读 xlsx，不经 office 的 `needs`**：office 的 `readXlsx` 给的是单元格的值与公式文本，重算还要它不给的东西——`calcPr` 的迭代设置、数组公式与动态数组的范围和单元格元数据、表的定义（结构化引用）——写回新值也要拿着整个包改；而且中间结果没有业务含义、也没有要共用的已加载模型或进程（2.2 节用 `needs` 的理由），经契约传一遍 base64 只多一次编码与解析。读包的限额与 office 相同（`gear.yaml` 的 `limits`）。

## 用例

`tests/cases/calculate.json` 由 `go run ./tests/make tests` 生成，期望值都不来自实现：

- **Excel 存过的工作簿**（`tests/sources/excel/`，352 个）：IronCalc 0.9.1 的测试工作簿（`ironcalc/`，MIT OR Apache-2.0）与 Apache POI 5.5.1 的测试工作簿（`poi/`，Apache-2.0），只收 `docProps/app.xml` 写着 Microsoft Excel（含 Mac、Online、Android 版）且不是手动计算的。Excel 存盘前算过全部公式，单元格里缓存的就是 Excel 的结果：生成器把它们（含数组范围里的）连同单元格的类型（`t`，没有值时它不再成立）从送去的文件里去掉，写成期望值，每个用例的 `source` 是那个工作簿在上游的地址。依赖时间、随机、机器、外部服务、加载项、透视表与模拟运算表的函数（`tests/make/excel.go` 的 `excluded`）与引用外部工作簿的公式不测：它们换成存着 Excel 结果的常量，用到它们的公式照测。
- **Microsoft 函数参考的例子**（`tests/sources/microsoft/`，`extract.py` 从各函数的参考页取出例子表）：只存数据——公式用到的输入单元格、公式、页面印的结果与页面的网址，页面的说明文字（表头、Description 列、结果后面的解释）不存。每张表的输入照页面说的放在从 A1 起的位置，每行公式一个用例，期望值是页面印的结果；页面印的是格式化后的数，所以公式套上 `ROUND` 到印出的位数（百分数多两位）、日期套上 `INT`。读不回一个值的结果（几个值、时间、一段解释）不收；调用页面里别处定义的名字（LAMBDA 的名字、数据类型的方法）的不收；`tests/make/microsoft.go` 的 `skipped` 写明另外三行为什么不收。
- **Formulon 的 Excel oracle**（`tests/sources/formulon/`，Formulon v0.19.0 的 `tests/oracle/targets/mac-365-en_US/golden`，Apache-2.0，`LICENSE` 与 `NOTICE` 放在旁边）：Formulon 的维护者在 Mac Excel 365（en-US）里把每个公式输进新工作簿的 Z1（或它写的单元格）、先填好 setup 的单元格，读回 Excel 的结果。每个成为一个用例，`outputs` 只要公式的单元格或溢出范围（setup 里的公式只是输入）。没有期望值的、调用 `excluded` 里的函数或 ENCODEURL（Mac 版 Excel 没有它，答 `#NAME?`）的、带合并单元格的（契约的单元格写不出）不收（`tests/make/formulon.go`）。
- **行为**（`tests/make/semantics.go`）：1900 与 1904 日期系统、循环引用与迭代、溢出与 `#SPILL!`、`outputs`、不能用的文件；出处是 Microsoft 讲这些行为的文章，只由契约定的写 `reference`。
- **数字怎样比**：结果按 15 位有效数字精确比；结果取决于近似在哪里停下的函数（IRR、RATE、XIRR 照 Microsoft 写明的收敛精度，贝塞尔函数、迭代求解的反分布函数、YIELD 与 ODDFYIELD 照算法的精度），用到它们的公式在期望的单元格上带 `tolerance`（相对容差，`internal/casejson` 的 `Tolerance`），每个函数的容差与理由在 `tests/make/tolerance.go`。

- 契约：[`contract/openapi.yaml`](contract/openapi.yaml)；清单：[`gear.yaml`](gear.yaml)。改了契约后跑 `go generate ./gen/...`，再 `go mod tidy`：骨架没有操作，`gen/` 不引用 `github.com/go-faster/errors` 与 `github.com/go-faster/jx`，它们在 `go.mod` 里是 `// indirect`；第一个操作生成后 `gen/` 直接引用它们，`go mod tidy` 把它们改成直接依赖，不提交这一步 gearcheck 的整洁检查就失败。
- 各语言的实现都要通过的用例：`tests/cases/<操作>.json`，一个操作一个文件（`operation`、`cases`）。每个用例是一批里的一项：`params` 是整批共用的参数，`gear_test.go` 的 `batch` 写明哪几个字段组成请求里的一项（`a_text:a` 把用例的 `a_text` 放进那一项的 `a`；只写一个不带 `:` 的字段时，那一项就是这个字段的值本身），其余字段是这一项的结果；`batch` 的字段为空时，用例的 `request` 是整个请求，其余字段是整个响应。`note` 是用例的说明，不参与比较。用例里的数读成 `json.Number`，保留原文（`1.10` 不变成 `1.1`）原样发出；结果与用例按数值精确比、不按写法（`1.1` 等于 `1.10`，超出 float64 精度的整数也分得开）——读与比只在 `internal/casejson`，`gear_test.go` 与 `bench/` 都用它。同一组 `params` 的用例合成一批发出，超过契约里那个字段的 `maxItems` 时分成几批。
- Go：`github.com/ZhijieGears/formula`；`formula.New(数据目录, 配置)` 实现生成的 `gen.Handler`，`Open`、`Handler`、`Manifest` 与 `New` 的签名每个 Gear 都一样（没有数据的也收数据目录、不用它；gearcheck 核对），launchpad 在进程内直接调，远程调用用 `gen.Client`，签名相同。操作的错误响应引用契约里的 `#/components/responses/Problem`，`Gear.NewError` 用 `gearkit.ProblemFor` 填它。
- 单独运行：`gear-formula serve --socket PATH` 或 `--port N`，有数据时加 `--data DIR`，有模型时加 `--models DIR`，配置用 `--config FILE`；`/healthz`、`/manifest` 与 `Gear-Timeout` 头来自 [gearkit](https://github.com/ZhijieGears/gearkit)。
- 每个期望值写明出处（launchpad `docs/platform/gears.md` 2.4 节）：每个用例的 `source` 是外部出处的网址（`https://…`：法规或官方的例题、官方计算器的输出、标准的测试向量），或 `reference`（`tests/make/` 的参照实现算出、或 `tests/sources/` 下存的参照输出，两者至少有一个）；实现回显的字段（例如所用规则的版本）列在文件的 `echo` 里，不参与比较；结果里嵌套的字段写成路径（`symbols.position`，经过列表时对每一项）。`TestCaseSources` 查每个用例都写了。
- 要靠构建标签才编进来的部分（默认不该编进来的：要专利许可的编解码，例如 image 的 `heic`；要 C 库的）：标签写进 `gear.yaml` 的 `build_tags`。用例里写 `without: {<标签>: {<字段>: <没编进它时的期望值>, …}}`，值为 `null` 的字段那时不出现；带这个标签编译的测试文件里写 `func init() { casejson.Built["<标签>"] = true }`。`gear_test.go` 与 `bench/cases` 读用例时按这次编进了哪些换上对应的期望值。gearcheck 核对代码里用到的标签（`//go:build` 与 `casejson.Built` 的键）正是 `build_tags` 声明的，并对每个标签多跑一轮 lint 与测试（devkit 的 README），Gear 自己不写再跑一遍测试的代码；标签要 C 库时，`ci.yml` 给 `go-gear.yml` 加 `apt-packages: <Ubuntu 包名>`。
- `tests/make/`：程序生成的用例的生成器与参照实现，一个 Go 的 `main` 包：`go run ./tests/make <目录>` 把它生成的文件按在 `tests/` 下的相对路径（`cases/<操作>.json`、`sources/…`）写进那个目录；`TestGeneratedCasesAreCurrent` 重新生成、逐字节比提交的文件，CI 里随测试一起跑；它不能导入被测的实现（模块里只许 `internal/casejson`），否则写进去的是实现回显。改了生成器后跑 `go run ./tests/make tests` 再提交。没有 `tests/make/` 时这项不跑。
- 加载单位（数据包、原始文件、模型与从代码或数据建出来的东西）在 `New` 里登记进 `gearkit.Units`，默认启动时加载，配置的 `lazy` 改成第一次用到时（只由项目选）。测试在启动时加载的方式下跑全部用例；懒加载只验证两件事（launchpad `docs/platform/performance.md` 第 2 节）：`gear_test.go` 的 `unitCase` 给每个单位指定一条用到它的用例（文件与 `note`），`TestLazyUnitsLoadOnFirstUse` 在全懒的 Gear 上跑它，再让 8 个请求同时第一次用到它；CI 带 `-race`（`ci.yml` 的 `race: true`）。数据包与原始文件的构建程序在 `data/`：`go run ./data/build`（用法见 gearkit 的 README）。
- 测试用发布了的数据包，不在每次运行时重建数据或重新生成表：要从代码或来源建出来的，缓存在临时目录之外、以输入的哈希为键；生成的文件是不是最新的，只在 `TestGeneratedCasesAreCurrent` 里比一次（calendar 的整套测试由此从 28.9 s 降到 1.8 s）。
- 比较分配次数的测试在 `-race` 下数不准（竞态检测时 `sync.Pool` 随机丢掉放回的对象）：这项比较放进一对文件，`//go:build !race` 的那份比，`//go:build race` 的那份只跳过这一项，其余照常跑。

功能目录分给这个 Gear 的功能：

- Excel 公式重算（兼容 Excel 函数）

每个功能做到了哪一步、依据哪些标准与法规、五类候选找到了什么、比过哪些、选了哪个：[`candidates.yaml`](candidates.yaml)（写法见 devkit 的 README）。

## 没做的

- 算，但不拿 Excel 存的值测：NOW、TODAY、RAND、RANDBETWEEN、RANDARRAY（请求的时刻与随机数，每次不同）。
- 不算（单元格是 `#NAME?`，函数名列在 `unsupported`）：INFO、CELL（读机器、文件路径与列宽）；WEBSERVICE、FILTERXML、STOCKHISTORY、IMAGE、PY、COPILOT、TRANSLATE、DETECTLANGUAGE、RTD（外部服务）；CALL、REGISTER.ID、SQL.REQUEST、EUROCONVERT（加载项）；FIELDVALUE、ENTITY（链接数据类型）；CUBE 系列、GETPIVOTDATA、GROUPBY、PIVOTBY（数据模型与透视表）；PHONETIC；模拟运算表（TABLE）。这份清单就是 `tests/make/excel.go` 的 `excluded`。
- 外部工作簿不打开，引用它们的公式是 `#REF!`。

## 候选与选择

还在比（`candidates.yaml` 的部分“重算”）。第一轮在 352 个 Excel 存过的工作簿上原生跑了能跑的候选，没有一个全过：Formulon（C++）工作簿全对的最多（315/352，单元格 103735/104347），其次 IronCalc（Rust，268/352）、formualizer（Rust，174/352）、Apache POI（Java，127/352）、excelize（Go，93/352）与 Univer（JavaScript，见它的 `why`）；LibreOffice 只能经 Office 转换服务逐个文件转换。各自差在哪写在每个候选的 `why`。

用 devkit 的 `gearbench` 量（用法与 `bench/` 的约定见 devkit 的 README），原始输出在 `bench/results/`；报“可以测了”之前跑 `gearbench -check <部分名>…`。`bench/` 的分工：

- `bench/cases`：每个部分的用例，`Sources[<部分名>] = cases.Source{…}`：`File` 是 `tests/cases/` 下的文件，`Select` 从中挑；要靠程序生成的（太大不便提交，或由参数造出来）写 `Generate`，接在选出的之后，只用生成的时不写 `File`。
- `bench/adapt/<候选>`：每个候选怎样调，`Prepare(用例) 输入` 与 `Run(输入) 结果`。把用例变成候选要的输入（编码、组请求、建对象）都放在 `Prepare` 里：每个用例只做一次、在计时之外，计时的只有 `Run`；不要在 `Run` 里再按用例内容找缓存。
- `bench/compare/parts.go`：每个部分的 `Part`，列出候选（`Name`、`Footprint`、它的 `Prepare` 与 `Run`；没通过适配、不计时的候选不写 `Footprint`，只跑正确性测试，`bench/list` 照样列出它、程序名留空）；结果不能按 JSON 原样比的（像素、有损编码）写 `Check`，代替原样比较。
- `bench/footprint/<程序>/main.go`：只有一行 `measure.Run(<部分名>, <候选>.Prepare, <候选>.Run)`，`baseline` 是 `measure.Run("", nil, nil)`；经 cgo 在 C 的堆上分配的候选用 `cheap.RunC`（`bench/footprint/measure/cheap`，把 glibc `mallinfo2` 量到的 C 堆的增长加进读数，只有它要 C 编译器；没有这种候选的 Gear 删掉 `cheap/`，别的不用改）。`measure` 带着每个程序共有的部分（Gear 的 `gen`、读用例），所以 `baseline` 不会比候选重；测试守着每个程序都从 `measure` 起。
- `bench/load`：量加载（`gearbench -load`）：装上已发布的数据包，项目提供的表（`gear.yaml` 的 `provided`）从 `tests/data/<表>.csv` 的样例行建出来。
- 别的语言按原生方式量的候选列在 `bench/native.yaml`。

## 版本

Go 1.27.4。

## 许可证

Apache-2.0。
