package securityaudit

import (
	"bufio"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// maxSignalsPerKind caps each signal list so a large repository does not
// produce a prompt that crowds out the code the agent has to read.
const maxSignalsPerKind = 12

const (
	maxModelFiles    = 20000
	maxScannedBytes  = 1 << 20
	maxHotspotsShown = 15
)

type signalRule struct {
	kind    string
	entry   bool
	pattern *regexp.Regexp
}

var goSignalRules = []signalRule{
	{"http-handler", true, regexp.MustCompile(`\bhttp\.(HandleFunc|Handle|ListenAndServe|ListenAndServeTLS)\(|\.(GET|POST|PUT|DELETE|PATCH)\(\s*"|\bgin\.|\becho\.New|\bchi\.NewRouter|\bmux\.NewRouter`)},
	{"websocket-or-rpc", true, regexp.MustCompile(`websocket\.|\bgrpc\.NewServer|\brpc\.Register`)},
	{"cli-args", true, regexp.MustCompile(`\bos\.Args\b|\bflag\.Parse\(|cobra\.Command\{`)},
	{"environment", true, regexp.MustCompile(`\bos\.(Getenv|LookupEnv|Environ)\(`)},
	{"file-read", true, regexp.MustCompile(`\bos\.(ReadFile|Open|OpenFile)\(|\bioutil\.ReadFile\(`)},
	{"stdin", true, regexp.MustCompile(`\bos\.Stdin\b`)},
	{"deserialization", true, regexp.MustCompile(`\b(json|xml|yaml|toml)\.(Unmarshal|NewDecoder)\(|\bgob\.NewDecoder\(`)},
	{"archive-extract", true, regexp.MustCompile(`\b(zip|tar)\.(NewReader|OpenReader)\(`)},
	{"command-exec", false, regexp.MustCompile(`\bexec\.Command(Context)?\(`)},
	{"sql-query", false, regexp.MustCompile(`\b\w*([dD][bB]|[tT]x|[cC]onn|[sS]tmt|[sS]ql)\w*\.(Query|QueryRow|QueryContext|QueryRowContext|Exec|ExecContext)\(`)},
	{"file-write", false, regexp.MustCompile(`\bos\.(WriteFile|Create|MkdirAll|Mkdir|Remove|RemoveAll|Rename|Symlink)\(`)},
	{"html-template", false, regexp.MustCompile(`template\.(HTML|JS|URL)\(|"text/template"`)},
	{"outbound-request", false, regexp.MustCompile(`\bhttp\.(Get|Post|NewRequest|NewRequestWithContext)\(|\bnet\.Dial(Timeout)?\(`)},
	{"unsafe-or-reflect", false, regexp.MustCompile(`"unsafe"|\bunsafe\.Pointer`)},
	{"weak-random", false, regexp.MustCompile(`"math/rand"`)},
}

var pythonSignalRules = []signalRule{
	{"http-handler", true, regexp.MustCompile(`@\w+\.(?:route|get|post|put|delete|patch)\(|\b(?:Flask|FastAPI|Blueprint)\(|\bdjango\.|def\s+(?:handle|view)\w*\(`)},
	{"cli-args", true, regexp.MustCompile(`\bsys\.argv\b|\bargparse\.ArgumentParser\b`)},
	{"environment", true, regexp.MustCompile(`\bos\.(?:environ|getenv)\b`)},
	{"file-read", true, regexp.MustCompile(`\bopen\s*\(|\bPath\([^)]*\)\.read_text\(`)},
	{"stdin", true, regexp.MustCompile(`\bsys\.stdin\b|\binput\s*\(`)},
	{"deserialization", true, regexp.MustCompile(`\b(?:pickle\.loads?|yaml\.load|marshal\.loads|json\.loads)\s*\(`)},
	{"command-exec", false, regexp.MustCompile(`\b(?:os\.system|os\.popen|subprocess\.(?:run|Popen|call|check_output|check_call))\s*\(`)},
	{"sql-query", false, regexp.MustCompile(`\.execute\s*\(|\bcursor\s*\.`)},
	{"outbound-request", false, regexp.MustCompile(`\b(?:requests|httpx)\.(?:get|post|put|delete|request)\s*\(|\burlopen\s*\(`)},
	{"dynamic-eval", false, regexp.MustCompile(`\b(?:eval|exec)\s*\(`)},
	{"template-injection", false, regexp.MustCompile(`\brender_template_string\s*\(|\bTemplate\s*\(`)},
	{"file-write", false, regexp.MustCompile(`\bopen\s*\([^)]*['"][wa]|\bos\.remove\b|\bshutil\.(?:rmtree|copy|move)\b`)},
}

var jsSignalRules = []signalRule{
	{"http-handler", true, regexp.MustCompile(`\b(?:app|router|server)\.(?:get|post|put|patch|delete|all|use)\s*\(|\bhttp\.createServer\s*\(|\bexpress\s*\(`)},
	{"cli-args", true, regexp.MustCompile(`\bprocess\.argv\b|\byargs\b|\bcommander\b`)},
	{"environment", true, regexp.MustCompile(`\bprocess\.env\b`)},
	{"file-read", true, regexp.MustCompile(`\bfs(?:\.promises)?\.(?:readFile|readFileSync|createReadStream)\s*\(`)},
	{"stdin", true, regexp.MustCompile(`\bprocess\.stdin\b|\breadline\b`)},
	{"deserialization", true, regexp.MustCompile(`\bJSON\.parse\s*\(|\byaml\.(?:load|parse)\s*\(|\bdeserialize\s*\(`)},
	{"command-exec", false, regexp.MustCompile(`\b(?:child_process\.)?(?:exec|execSync|spawn|spawnSync|execFile)\s*\(`)},
	{"sql-query", false, regexp.MustCompile(`\.(?:query|execute|raw|prepare)\s*\(`)},
	{"outbound-request", false, regexp.MustCompile(`\b(?:fetch|axios(?:\.\w+)?|http\.request|https\.request)\s*\(`)},
	{"html-template", false, regexp.MustCompile(`\b(?:innerHTML|outerHTML|document\.write|dangerouslySetInnerHTML)\b`)},
	{"dynamic-eval", false, regexp.MustCompile(`\b(?:eval|new\s+Function)\s*\(`)},
	{"file-write", false, regexp.MustCompile(`\bfs(?:\.promises)?\.(?:writeFile|writeFileSync|unlink|rm|rmSync|rename)\s*\(`)},
}

var rubySignalRules = []signalRule{
	{"http-handler", true, regexp.MustCompile(`\b(?:get|post|put|patch|delete)\s+['"]/|\bRails\.application|\bSinatra\b|\bparams\[`)},
	{"cli-args", true, regexp.MustCompile(`\bARGV\b|\bOptionParser\b`)},
	{"environment", true, regexp.MustCompile(`\bENV\[|\bENV\.fetch\b`)},
	{"file-read", true, regexp.MustCompile(`\bFile\.(?:read|open)\s*\(|\bIO\.read\s*\(`)},
	{"stdin", true, regexp.MustCompile(`\bSTDIN\b|\bgets\b`)},
	{"deserialization", true, regexp.MustCompile(`\b(?:YAML\.load|Marshal\.load|JSON\.parse)\s*\(`)},
	{"command-exec", false, regexp.MustCompile(`\b(?:system|exec|spawn)\s*\(|\bOpen3\.`)},
	{"sql-query", false, regexp.MustCompile(`\.(?:execute|query)\s*\(`)},
	{"outbound-request", false, regexp.MustCompile(`\b(?:Net::HTTP|HTTParty|Faraday)\b`)},
	{"dynamic-eval", false, regexp.MustCompile(`\b(?:eval|instance_eval|class_eval)\s*\(`)},
	{"template-injection", false, regexp.MustCompile(`\bERB\.new\s*\(|\brender\s+inline:`)},
	{"file-write", false, regexp.MustCompile(`\bFile\.(?:write|delete|unlink)\s*\(`)},
}

var phpSignalRules = []signalRule{
	{"http-handler", true, regexp.MustCompile(`\$_SERVER\[['"]REQUEST_URI|\$_GET\[|\$_POST\[|\$_REQUEST\[`)},
	{"cli-args", true, regexp.MustCompile(`\b\$argv\b|\bgetopt\s*\(`)},
	{"environment", true, regexp.MustCompile(`\bgetenv\s*\(|\$_ENV\[`)},
	{"file-read", true, regexp.MustCompile(`\bfile_get_contents\s*\(|\bfopen\s*\(|\breadfile\s*\(`)},
	{"stdin", true, regexp.MustCompile(`\bSTDIN\b|\bphp://stdin\b`)},
	{"deserialization", true, regexp.MustCompile(`\bunserialize\s*\(|\bjson_decode\s*\(`)},
	{"command-exec", false, regexp.MustCompile(`\b(?:system|exec|shell_exec|passthru|popen|proc_open)\s*\(`)},
	{"sql-query", false, regexp.MustCompile(`\b(?:mysqli_query|pg_query)\s*\(|->query\s*\(|->prepare\s*\(`)},
	{"outbound-request", false, regexp.MustCompile(`\bcurl_exec\s*\(|\bfile_get_contents\s*\(\s*['"]https?://`)},
	{"dynamic-eval", false, regexp.MustCompile(`\b(?:eval|assert)\s*\(|\bcreate_function\s*\(`)},
	{"file-write", false, regexp.MustCompile(`\b(?:file_put_contents|unlink|move_uploaded_file)\s*\(`)},
}

var jvmSignalRules = []signalRule{
	{"http-handler", true, regexp.MustCompile(`@(?:RequestMapping|GetMapping|PostMapping|PutMapping|DeleteMapping|PatchMapping)\b|\bHttpServletRequest\b|\bServerSocket\b`)},
	{"cli-args", true, regexp.MustCompile(`\bargs\[|\bCommandLineRunner\b`)},
	{"environment", true, regexp.MustCompile(`\bSystem\.getenv\s*\(|\bSystem\.getProperty\s*\(`)},
	{"file-read", true, regexp.MustCompile(`\bFiles\.(?:readString|readAllBytes|newInputStream|readAllLines)\s*\(|\bFileInputStream\b|\bFile\s*\(`)},
	{"deserialization", true, regexp.MustCompile(`\bObjectInputStream\b|\bXMLDecoder\b|\breadObject\s*\(`)},
	{"command-exec", false, regexp.MustCompile(`\bRuntime\.getRuntime\(\)\.exec\s*\(|\bProcessBuilder\b`)},
	{"sql-query", false, regexp.MustCompile(`\.(?:executeQuery|executeUpdate|execute)\s*\(|\bcreateStatement\s*\(`)},
	{"outbound-request", false, regexp.MustCompile(`\bHttpClient\b|\bHttpURLConnection\b|\bURL\s*\(`)},
	{"template-injection", false, regexp.MustCompile(`\bSpelExpressionParser\b|\bFreemarker\b|\bThymeleaf\b`)},
	{"dynamic-eval", false, regexp.MustCompile(`\bScriptEngine\b|\bGroovyShell\b`)},
	{"file-write", false, regexp.MustCompile(`\bFiles\.(?:write|writeString|delete|copy|move)\s*\(|\bFileOutputStream\b`)},
}

var csharpSignalRules = []signalRule{
	{"http-handler", true, regexp.MustCompile(`\bHttpContext\b|\bControllerBase\b|\[(?:HttpGet|HttpPost|HttpPut|HttpDelete|Route)\b`)},
	{"cli-args", true, regexp.MustCompile(`\bEnvironment\.GetCommandLineArgs\s*\(|\bargs\[`)},
	{"environment", true, regexp.MustCompile(`\bEnvironment\.GetEnvironmentVariable\s*\(`)},
	{"file-read", true, regexp.MustCompile(`\bFile\.(?:ReadAllText|ReadAllBytes|OpenRead|ReadLines)\s*\(`)},
	{"deserialization", true, regexp.MustCompile(`\bBinaryFormatter\b|\bJsonConvert\.DeserializeObject\s*\(|\bXmlSerializer\b`)},
	{"command-exec", false, regexp.MustCompile(`\bProcess\.Start\s*\(|\bProcessStartInfo\b`)},
	{"sql-query", false, regexp.MustCompile(`\bSqlCommand\b|\.Execute(?:Reader|NonQuery|Scalar)\s*\(`)},
	{"outbound-request", false, regexp.MustCompile(`\bHttpClient\b|\bWebClient\b|\bHttpWebRequest\b`)},
	{"html-template", false, regexp.MustCompile(`\bHtmlString\b|\bHtml\.Raw\s*\(|\bResponse\.Write\s*\(`)},
	{"dynamic-eval", false, regexp.MustCompile(`\bCSharpScript\b|\bRoslyn\b`)},
}

var rustSignalRules = []signalRule{
	{"http-handler", true, regexp.MustCompile(`\b(?:axum::Router|warp::|actix_web::|rocket::|hyper::Server)|\bRouter::new\s*\(`)},
	{"cli-args", true, regexp.MustCompile(`\bstd::env::args(?:_os)?\s*\(|\bclap\b|\bstructopt\b`)},
	{"environment", true, regexp.MustCompile(`\bstd::env::var(?:_os)?\s*\(|\benv::var\s*\(`)},
	{"file-read", true, regexp.MustCompile(`\b(?:std::fs|fs)::(?:read|read_to_string|File::open)\s*\(`)},
	{"stdin", true, regexp.MustCompile(`\bstd::io::stdin\s*\(`)},
	{"deserialization", true, regexp.MustCompile(`\bserde_json::from_(?:str|reader|slice)\s*\(|\bbincode::deserialize\s*\(|\btoml::from_str\s*\(`)},
	{"command-exec", false, regexp.MustCompile(`\bCommand::new\s*\(`)},
	{"sql-query", false, regexp.MustCompile(`\b(?:sqlx::query|diesel::sql_query)\s*\(|\.query\s*\(`)},
	{"outbound-request", false, regexp.MustCompile(`\breqwest::|\.get\s*\(\s*&?url|\bhyper::`)},
	{"file-write", false, regexp.MustCompile(`\b(?:std::fs|fs)::(?:write|remove_file|remove_dir_all|rename)\s*\(`)},
}

var swiftSignalRules = []signalRule{
	{"http-handler", true, regexp.MustCompile(`@(?:Get|Post|Put|Delete|Patch)\b|\bapp\.(?:get|post|put|patch|delete)\s*\(|\bRouter\b`)},
	{"cli-args", true, regexp.MustCompile(`\bCommandLine\.arguments\b`)},
	{"environment", true, regexp.MustCompile(`\bProcessInfo\.process\.environment\b|\bgetenv\s*\(`)},
	{"file-read", true, regexp.MustCompile(`\bString\s*\(\s*contentsOf:|\bData\s*\(\s*contentsOf:|\bFileHandle\b`)},
	{"stdin", true, regexp.MustCompile(`\breadLine\s*\(|\bFileHandle\.standardInput\b`)},
	{"deserialization", true, regexp.MustCompile(`\bJSONDecoder\s*\(|\bPropertyListDecoder\s*\(|\bNSKeyedUnarchiver\b`)},
	{"command-exec", false, regexp.MustCompile(`\bProcess\s*\(|\bNSTask\b`)},
	{"sql-query", false, regexp.MustCompile(`\.execute\s*\(|\bsqlite3_`)},
	{"outbound-request", false, regexp.MustCompile(`\bURLSession\b|\bURLRequest\b`)},
	{"dynamic-eval", false, regexp.MustCompile(`\bNSClassFromString\s*\(|\bobjc_msgSend\b`)},
	{"file-write", false, regexp.MustCompile(`\.write\s*\(\s*to:|\bFileManager\.default\.(?:removeItem|createFile)`)},
}

var dartSignalRules = []signalRule{
	{"http-handler", true, regexp.MustCompile(`\bHttpServer\.bind\s*\(|@Route\b|\bRouter\s*\(`)},
	{"environment", true, regexp.MustCompile(`\bPlatform\.environment\b|\bString\.fromEnvironment\s*\(`)},
	{"file-read", true, regexp.MustCompile(`\.readAs(?:String|Bytes|Lines)\s*\(`)},
	{"stdin", true, regexp.MustCompile(`\bstdin\b`)},
	{"deserialization", true, regexp.MustCompile(`\bjsonDecode\s*\(`)},
	{"command-exec", false, regexp.MustCompile(`\bProcess\.(?:run|runSync|start)\s*\(`)},
	{"sql-query", false, regexp.MustCompile(`\.(?:rawQuery|query|execute)\s*\(`)},
	{"outbound-request", false, regexp.MustCompile(`\bHttpClient\s*\(|\bhttp\.(?:get|post|put|delete)\s*\(`)},
	{"html-template", false, regexp.MustCompile(`\binnerHTML\b`)},
	{"dynamic-eval", false, regexp.MustCompile(`\bFunction\.apply\s*\(|dart:mirrors`)},
	{"file-write", false, regexp.MustCompile(`\.writeAs(?:String|Bytes)\s*\(|\.deleteSync\s*\(`)},
}

var elixirSignalRules = []signalRule{
	{"http-handler", true, regexp.MustCompile(`\bPlug\.Conn\b|\bPhoenix\.Controller\b|^\s*(?:get|post|put|patch|delete|live)\s+"/`)},
	{"cli-args", true, regexp.MustCompile(`\bSystem\.argv\b|\bOptionParser\.parse\b`)},
	{"environment", true, regexp.MustCompile(`\bSystem\.get_env\b`)},
	{"file-read", true, regexp.MustCompile(`\bFile\.(?:read|read!|stream!)\s*\(`)},
	{"stdin", true, regexp.MustCompile(`\bIO\.(?:gets|stream)\b`)},
	{"deserialization", true, regexp.MustCompile(`:erlang\.binary_to_term\b|\bJason\.decode!?\s*\(`)},
	{"command-exec", false, regexp.MustCompile(`\bSystem\.cmd\s*\(|\bPort\.open\s*\(|:os\.cmd\s*\(`)},
	{"sql-query", false, regexp.MustCompile(`\bRepo\.(?:query|query!)\s*\(|\bEcto\.Adapters\.SQL\.query\b`)},
	{"outbound-request", false, regexp.MustCompile(`\bHTTPoison\.|\bReq\.(?:get|post|put|delete)\s*\(`)},
	{"template-injection", false, regexp.MustCompile(`\bEEx\.eval_string\s*\(`)},
	{"file-write", false, regexp.MustCompile(`\bFile\.(?:write|write!|rm|rm!)\s*\(`)},
}

var zigSignalRules = []signalRule{
	{"http-handler", true, regexp.MustCompile(`\bstd\.http\.Server\b|\.listen\s*\(`)},
	{"cli-args", true, regexp.MustCompile(`\bstd\.process\.args(?:Alloc|WithAllocator)?\b`)},
	{"environment", true, regexp.MustCompile(`\bstd\.process\.getEnvVar\w*|\bstd\.posix\.getenv\b`)},
	{"file-read", true, regexp.MustCompile(`\.(?:readFileAlloc|readToEndAlloc)\s*\(|\.openFile\s*\(`)},
	{"stdin", true, regexp.MustCompile(`\bstd\.io\.getStdIn\b`)},
	{"deserialization", true, regexp.MustCompile(`\bstd\.json\.parseFrom(?:Slice|TokenSource)\b`)},
	{"command-exec", false, regexp.MustCompile(`\bstd\.process\.Child\b|\bstd\.Child\b`)},
	{"sql-query", false, regexp.MustCompile(`\.(?:exec|query)\s*\(`)},
	{"outbound-request", false, regexp.MustCompile(`\bstd\.http\.Client\b|\.fetch\s*\(`)},
	{"file-write", false, regexp.MustCompile(`\.(?:writeFile|createFile|deleteFile)\s*\(`)},
}

var soliditySignalRules = []signalRule{
	{"http-handler", true, regexp.MustCompile(`\bfunction\s+\w+\s*\([^)]*\)\s*(?:external|public)\b|\breceive\s*\(|\bfallback\s*\(`)},
	{"deserialization", true, regexp.MustCompile(`\babi\.decode\w*\s*\(`)},
	{"command-exec", false, regexp.MustCompile(`\.delegatecall\s*\(|\.call\{|selfdestruct\s*\(`)},
	{"dynamic-eval", false, regexp.MustCompile(`\bdelegatecall\b|\bselfdestruct\s*\(`)},
	{"file-write", false, regexp.MustCompile(`\.(?:transfer|send)\s*\(`)},
	{"outbound-request", false, regexp.MustCompile(`\bcreate2?\s*\(`)},
}

var luaSignalRules = []signalRule{
	{"http-handler", true, regexp.MustCompile(`\bngx\.|\bcontent_by_lua\b|^\s*(?:app|router):(?:get|post|put|delete)\s*\(`)},
	{"cli-args", true, regexp.MustCompile(`\barg\[`)},
	{"environment", true, regexp.MustCompile(`\bos\.getenv\s*\(`)},
	{"file-read", true, regexp.MustCompile(`\bio\.(?:open|lines|read)\s*\(`)},
	{"stdin", true, regexp.MustCompile(`\bio\.stdin\b`)},
	{"deserialization", true, regexp.MustCompile(`\bcjson\.decode\s*\(`)},
	{"command-exec", false, regexp.MustCompile(`\bos\.execute\s*\(|\bio\.popen\s*\(`)},
	{"outbound-request", false, regexp.MustCompile(`\bngx\.socket\b|\bresty\.http\b|\bhttp\.request\s*\(`)},
	{"dynamic-eval", false, regexp.MustCompile(`\b(?:load|loadstring|dofile|loadfile)\s*\(`)},
	{"file-write", false, regexp.MustCompile(`\bio\.open\s*\([^)]*['"][wa]|\bos\.remove\s*\(`)},
}

var bashSignalRules = []signalRule{
	{"cli-args", true, regexp.MustCompile(`\$\{?(?:[1-9]|@|\*)\b|^\s*read\s`)},
	{"environment", true, regexp.MustCompile(`\$\{?(?:HOME|PATH|USER|SHELL|TMPDIR|IFS|ENV|BASH_ENV|[A-Z_]*(?:TOKEN|SECRET|KEY|PASSWORD|URL|HOST|PORT)[A-Z0-9_]*)\b`)},
	{"file-read", true, regexp.MustCompile(`\b(?:cat|head|tail|source)\s+`)},
	{"command-exec", false, regexp.MustCompile(`\b(?:eval|exec)\b|\b(?:sh|bash)\s+-c\b|\$\(`)},
	{"outbound-request", false, regexp.MustCompile(`\b(?:curl|wget)\s+`)},
	{"file-write", false, regexp.MustCompile(`(?:^|[^>])>{1,2}\s*[^&]|\b(?:rm|chmod|chown)\s+`)},
}

var cFamilySignalRules = []signalRule{
	{"cli-args", true, regexp.MustCompile(`\bmain\s*\(\s*int\s+\w+\s*,\s*char\s*\*+\s*\w+` + `|\bargv\s*\[`)},
	{"environment", true, regexp.MustCompile(`\bgetenv\s*\(|\bsecure_getenv\s*\(`)},
	{"file-read", true, regexp.MustCompile(`\b(?:fopen|open|ifstream|std::ifstream)\s*\(`)},
	{"stdin", true, regexp.MustCompile(`\bstdin\b|\bstd::cin\b`)},
	{"deserialization", true, regexp.MustCompile(`\b(?:yaml_parser_load|xmlReadMemory|json_tokener_parse|nlohmann::json::parse)\b`)},
	{"command-exec", false, regexp.MustCompile(`\b(?:system|popen|execl|execv|execvp|execve|posix_spawn|CreateProcess\w*)\s*\(`)},
	{"sql-query", false, regexp.MustCompile(`\b(?:sqlite3_exec|PQexec|mysql_query|sqlite3_prepare_v2)\s*\(`)},
	{"outbound-request", false, regexp.MustCompile(`\b(?:curl_easy_perform|connect|sendto|recvfrom)\s*\(`)},
	{"dynamic-eval", false, regexp.MustCompile(`\b(?:dlopen|dlsym)\s*\(`)},
	{"file-write", false, regexp.MustCompile(`\b(?:remove|unlink|rename|fwrite|ofstream|std::ofstream)\s*\(|->write\s*\(`)},
	{"unsafe-or-reflect", false, regexp.MustCompile(`\b(?:strcpy|strcat|sprintf|gets|scanf|memcpy|alloca)\s*\(`)},
}

var perlSignalRules = []signalRule{
	{"http-handler", true, regexp.MustCompile(`\bCGI\b|\bPlack::|\bparam\s*\(|\$q->param\b`)},
	{"cli-args", true, regexp.MustCompile(`\bARGV\b|\bGetOptions\b`)},
	{"environment", true, regexp.MustCompile(`\bENV\{|\$ENV\b`)},
	{"file-read", true, regexp.MustCompile(`\bopen\s*\(|\bFile::Slurp\b|\bslurp\s*\(`)},
	{"stdin", true, regexp.MustCompile(`\bSTDIN\b|\b<>`)},
	{"deserialization", true, regexp.MustCompile(`\bStorable::|\bYAML::Load\b|\bJSON::decode\b|\bYAML::XS::Load\b`)},
	{"command-exec", false, regexp.MustCompile(`\b(?:system|exec|qx)\b|\bopen\s*\([^)]*['"]\s*\|`)},
	{"sql-query", false, regexp.MustCompile(`->prepare\s*\(|->do\s*\(|\bDBI->connect\b`)},
	{"outbound-request", false, regexp.MustCompile(`\bLWP::|\bHTTP::Tiny\b|\bMojo::UserAgent\b`)},
	{"dynamic-eval", false, regexp.MustCompile(`\b(?:eval|readpipe)\b`)},
	{"file-write", false, regexp.MustCompile(`\bopen\s*\([^)]*['"]>|\bunlink\s*\(|\bFile::Path\b`)},
}

var rSignalRules = []signalRule{
	{"http-handler", true, regexp.MustCompile(`\bplumber\b|\bhttpuv\b|\bshiny\b|\brouter\s*\(`)},
	{"cli-args", true, regexp.MustCompile(`\bcommandArgs\s*\(`)},
	{"environment", true, regexp.MustCompile(`\bSys\.getenv\s*\(`)},
	{"file-read", true, regexp.MustCompile(`\b(?:read\.csv|read_csv|readLines|readRDS|scan|file)\s*\(`)},
	{"stdin", true, regexp.MustCompile(`\bstdin\s*\(|\breadline\s*\(`)},
	{"deserialization", true, regexp.MustCompile(`\b(?:unserialize|readRDS|fromJSON)\s*\(`)},
	{"command-exec", false, regexp.MustCompile(`\b(?:system|system2|shell)\s*\(`)},
	{"sql-query", false, regexp.MustCompile(`\b(?:dbGetQuery|dbExecute|dbSendQuery)\s*\(`)},
	{"outbound-request", false, regexp.MustCompile(`\b(?:curl|GET|POST|request)\s*\(|httr::|url\s*\(`)},
	{"dynamic-eval", false, regexp.MustCompile(`\b(?:eval|parse)\s*\(`)},
	{"file-write", false, regexp.MustCompile(`\b(?:writeLines|saveRDS|write_csv)\s*\(|\bunlink\s*\(`)},
}

var juliaSignalRules = []signalRule{
	{"http-handler", true, regexp.MustCompile(`@get|@post|HTTP\.Router|Genie\.|serve\s*\(`)},
	{"cli-args", true, regexp.MustCompile(`\bARGS\b`)},
	{"environment", true, regexp.MustCompile(`\bENV\[|get\(ENV`)},
	{"file-read", true, regexp.MustCompile(`\b(?:read|readlines|open|readdlm)\s*\(`)},
	{"stdin", true, regexp.MustCompile(`\bstdin\b`)},
	{"deserialization", true, regexp.MustCompile(`\b(?:JSON\.parse|JSON3\.read|deserialize|TOML\.parsefile)\s*\(`)},
	{"command-exec", false, regexp.MustCompile(`\b(?:run|pipeline|Cmd)\s*\(`)},
	{"sql-query", false, regexp.MustCompile(`\b(?:execute|DBInterface\.execute|query)\s*\(`)},
	{"outbound-request", false, regexp.MustCompile(`\b(?:HTTP\.get|HTTP\.post|Downloads\.download)\s*\(`)},
	{"dynamic-eval", false, regexp.MustCompile(`\b(?:eval|include_string|Meta\.parse)\s*\(`)},
	{"file-write", false, regexp.MustCompile(`\b(?:write|open\s*\([^)]*"w)`)},
}

var powerShellSignalRules = []signalRule{
	{"http-handler", true, regexp.MustCompile(`\bparam\s*\(|\$args\b`)},
	{"environment", true, regexp.MustCompile(`\$env:`)},
	{"file-read", true, regexp.MustCompile(`\b(?:Get-Content|Import-Csv|Get-ChildItem)\b`)},
	{"stdin", true, regexp.MustCompile(`\bRead-Host\b`)},
	{"deserialization", true, regexp.MustCompile(`\b(?:ConvertFrom-Json|Import-Clixml|ConvertFrom-Csv)\b`)},
	{"command-exec", false, regexp.MustCompile(`\b(?:Start-Process|Invoke-Expression|iex)\b`)},
	{"sql-query", false, regexp.MustCompile(`\b(?:Invoke-Sqlcmd|SqlCommand)\b`)},
	{"outbound-request", false, regexp.MustCompile(`\b(?:Invoke-WebRequest|Invoke-RestMethod|Net\.WebClient|Start-BitsTransfer)\b`)},
	{"dynamic-eval", false, regexp.MustCompile(`\b(?:Invoke-Expression|iex|Add-Type)\b`)},
	{"file-write", false, regexp.MustCompile(`\b(?:Set-Content|Out-File|Remove-Item)\b`)},
}

var erlangSignalRules = []signalRule{
	{"http-handler", true, regexp.MustCompile(`\bcowboy\b|\belli\b|\bplug\b`)},
	{"cli-args", true, regexp.MustCompile(`\bget_plain_arguments\b|\binit:get_arguments\b`)},
	{"environment", true, regexp.MustCompile(`\bos:getenv\s*\(`)},
	{"file-read", true, regexp.MustCompile(`\bfile:(?:read_file|open|read)\s*\(`)},
	{"stdin", true, regexp.MustCompile(`\bio:get_line\s*\(`)},
	{"deserialization", true, regexp.MustCompile(`\bbinary_to_term\s*\(|\bjsx:decode\b|\bjsone:decode\b`)},
	{"command-exec", false, regexp.MustCompile(`\bos:cmd\s*\(|\bopen_port\s*\(`)},
	{"sql-query", false, regexp.MustCompile(`\bepgsql:|\bmysql:query\b|\bsqlite3:`)},
	{"outbound-request", false, regexp.MustCompile(`\bhttpc:request\b|\bhackney:`)},
	{"dynamic-eval", false, regexp.MustCompile(`\berl_eval\b|\bcompile:forms\b`)},
	{"file-write", false, regexp.MustCompile(`\bfile:(?:write_file|delete|rename)\s*\(`)},
}

var clojureSignalRules = []signalRule{
	{"http-handler", true, regexp.MustCompile(`\bcompojure\b|\breitit\b|\bring\.|\bGET\s+"|\bPOST\s+"`)},
	{"cli-args", true, regexp.MustCompile(`\*command-line-args\*`)},
	{"environment", true, regexp.MustCompile(`System/getenv|\(getenv`)},
	{"file-read", true, regexp.MustCompile(`\(\s*(?:slurp|reader|io/reader)\b`)},
	{"stdin", true, regexp.MustCompile(`\*in\*|read-line`)},
	{"deserialization", true, regexp.MustCompile(`\b(?:read-string|clojure\.edn/read-string|cheshire/parse-string|json/parse-string)\b`)},
	{"command-exec", false, regexp.MustCompile(`clojure\.java\.shell/sh|shell/sh`)},
	{"sql-query", false, regexp.MustCompile(`\bjdbc/(?:query|execute!|query-first)\b`)},
	{"outbound-request", false, regexp.MustCompile(`clj-http|http/get|http/post|\bclient/get\b`)},
	{"dynamic-eval", false, regexp.MustCompile(`\(\s*(?:eval|load-string)\b`)},
	{"file-write", false, regexp.MustCompile(`\(\s*(?:spit|io/delete-file)\b`)},
}

var nimSignalRules = []signalRule{
	{"http-handler", true, regexp.MustCompile(`\basynchttpserver\b|\bjester\b|\bhttpbeast\b`)},
	{"cli-args", true, regexp.MustCompile(`\bcommandLineParams\b`)},
	{"environment", true, regexp.MustCompile(`\bgetEnv\s*\(`)},
	{"file-read", true, regexp.MustCompile(`\b(?:readFile|open)\s*\(`)},
	{"stdin", true, regexp.MustCompile(`\bstdin\b`)},
	{"deserialization", true, regexp.MustCompile(`\b(?:parseJson|fromJson|marshal)\b`)},
	{"command-exec", false, regexp.MustCompile(`\b(?:execCmd|execProcess|startProcess|execShellCmd)\b`)},
	{"sql-query", false, regexp.MustCompile(`\b(?:exec|query)\s*\(|\bdb_mysql\b|\bdb_postgres\b`)},
	{"outbound-request", false, regexp.MustCompile(`\b(?:httpclient|newHttpClient|getContent)\b`)},
	{"dynamic-eval", false, regexp.MustCompile(`\b(?:parseStmt|evalStmt|nimscript)\b`)},
	{"file-write", false, regexp.MustCompile(`\b(?:writeFile|removeFile|deleteFile)\b`)},
}

var crystalSignalRules = []signalRule{
	{"http-handler", true, regexp.MustCompile(`HTTP::Server|\bKemal\b|\bAmber\b|\brouter\b`)},
	{"cli-args", true, regexp.MustCompile(`\bARGV\b`)},
	{"environment", true, regexp.MustCompile(`\bENV\[`)},
	{"file-read", true, regexp.MustCompile(`\bFile\.(?:read|open|read_lines)\b`)},
	{"stdin", true, regexp.MustCompile(`\bSTDIN\b`)},
	{"deserialization", true, regexp.MustCompile(`\b(?:JSON\.parse|YAML\.parse)\b`)},
	{"command-exec", false, regexp.MustCompile(`\b(?:Process\.run|system)\s*\(|\bProcess\.new\b`)},
	{"sql-query", false, regexp.MustCompile(`\bDB\.(?:open|query|exec)\b`)},
	{"outbound-request", false, regexp.MustCompile(`\bHTTP::Client\b`)},
	{"dynamic-eval", false, regexp.MustCompile(`\b(?:eval|run)\s*\(`)},
	{"file-write", false, regexp.MustCompile(`\bFile\.(?:write|delete|open\s*\([^)]*["']w)`)},
}

var haskellSignalRules = []signalRule{
	{"http-handler", true, regexp.MustCompile(`\bScotty\b|\bYesod\b|\bServant\b|\bWarp\b`)},
	{"cli-args", true, regexp.MustCompile(`\bgetArgs\b`)},
	{"environment", true, regexp.MustCompile(`\bgetEnv\b|\blookupEnv\b`)},
	{"file-read", true, regexp.MustCompile(`\b(?:readFile|openFile|TIO\.readFile)\b`)},
	{"stdin", true, regexp.MustCompile(`\bgetLine\b|\bgetContents\b`)},
	{"deserialization", true, regexp.MustCompile(`\b(?:decode|eitherDecode|fromJSON)\b`)},
	{"command-exec", false, regexp.MustCompile(`\b(?:readProcess|callCommand|createProcess|callProcess)\b`)},
	{"sql-query", false, regexp.MustCompile(`\b(?:execute|query_|query)\b`)},
	{"outbound-request", false, regexp.MustCompile(`\bhttpLbs\b|\bhttp-client\b`)},
	{"dynamic-eval", false, regexp.MustCompile(`\bunsafePerformIO\b|\bGHC\.Dynamic\b`)},
	{"file-write", false, regexp.MustCompile(`\b(?:writeFile|appendFile|removeFile)\b`)},
}

var htmlSignalRules = []signalRule{
	{"client-input", true, regexp.MustCompile(`(?i)<(?:form|input|textarea|select)\b|\blocation\.(?:hash|search)\b|\bpostMessage\b`)},
	{"html-template", false, regexp.MustCompile(`\binnerHTML\b|\bouterHTML\b|\bdocument\.write\s*\(|\binsertAdjacentHTML\s*\(|\bdangerouslySetInnerHTML\b|srcDoc\s*=`)},
	{"dynamic-eval", false, regexp.MustCompile(`(?i)(?:href|src|action)\s*=\s*['"]\s*javascript:|\bon[a-z]+\s*=\s*['"]`)},
	{"deserialization", false, regexp.MustCompile(`\blocalStorage\.|\bsessionStorage\.|\bdocument\.cookie\b`)},
	{"outbound-request", false, regexp.MustCompile(`(?i)(?:src|href)\s*=\s*['"]https?://`)},
}

var cssSignalRules = []signalRule{
	{"outbound-request", false, regexp.MustCompile(`(?i)@import\b|url\(\s*['"]?\s*https?://`)},
	{"dynamic-eval", false, regexp.MustCompile(`(?i)\bexpression\s*\(|url\(\s*['"]?\s*javascript:|\bbehavior\s*:`)},
	{"html-template", false, regexp.MustCompile(`(?i)::(?:before|after)\s*\{[^}]*\bcontent\s*:`)},
}

func signalRulesFor(lang string) []signalRule {
	switch lang {
	case "go":
		return goSignalRules
	case "python":
		return pythonSignalRules
	case "javascript", "typescript":
		return jsSignalRules
	case "ruby":
		return rubySignalRules
	case "php":
		return phpSignalRules
	case "java", "kotlin", "scala", "groovy":
		return jvmSignalRules
	case "csharp", "fsharp", "vbnet":
		return csharpSignalRules
	case "rust":
		return rustSignalRules
	case "swift":
		return swiftSignalRules
	case "dart":
		return dartSignalRules
	case "elixir":
		return elixirSignalRules
	case "zig":
		return zigSignalRules
	case "solidity":
		return soliditySignalRules
	case "lua":
		return luaSignalRules
	case "bash":
		return bashSignalRules
	case "c", "cpp":
		return cFamilySignalRules
	case "perl":
		return perlSignalRules
	case "r":
		return rSignalRules
	case "julia":
		return juliaSignalRules
	case "powershell":
		return powerShellSignalRules
	case "erlang":
		return erlangSignalRules
	case "clojure":
		return clojureSignalRules
	case "nim":
		return nimSignalRules
	case "crystal":
		return crystalSignalRules
	case "haskell":
		return haskellSignalRules
	case "html":
		return htmlSignalRules
	case "css":
		return cssSignalRules
	default:
		return nil
	}
}

var languageByExt = map[string]string{
	".go": "go", ".py": "python", ".js": "javascript", ".mjs": "javascript", ".cjs": "javascript",
	".jsx": "javascript", ".ts": "typescript", ".tsx": "typescript", ".mts": "typescript", ".cts": "typescript",
	".java": "java", ".kt": "kotlin", ".kts": "kotlin", ".rs": "rust", ".c": "c", ".h": "c",
	".cc": "cpp", ".cpp": "cpp", ".cxx": "cpp", ".hpp": "cpp", ".hh": "cpp", ".cs": "csharp",
	".rb": "ruby", ".php": "php", ".swift": "swift",
	".dart": "dart", ".ex": "elixir", ".exs": "elixir", ".zig": "zig", ".sol": "solidity",
	".lua": "lua", ".sh": "bash", ".bats": "bash",
	".scala": "scala", ".groovy": "groovy", ".fs": "fsharp", ".vb": "vbnet", ".t": "perl",
	".r": "r", ".jl": "julia", ".ps1": "powershell", ".erl": "erlang", ".hrl": "erlang",
	".clj": "clojure", ".cljc": "clojure", ".nim": "nim", ".cr": "crystal",
	".hs": "haskell", ".lhs": "haskell",
	".html": "html", ".htm": "html", ".css": "css", ".scss": "css", ".sass": "css", ".less": "css",
}

var skipDirs = map[string]bool{
	"node_modules": true, "vendor": true, "dist": true, "build": true,
	"bin": true, "testdata": true, "target": true,
}

// BuildThreatModel inspects the project under root (limited to scope, a
// path under root, when non-empty) and returns the entry points, sinks and
// trust boundaries it can see without running anything. The result is a
// map for the agent, not a verdict: a sink is not a vulnerability.
func BuildThreatModel(ctx context.Context, root, scope string) (ThreatModel, error) {
	start := root
	if scope != "" {
		start = scope
		if !filepath.IsAbs(start) {
			start = filepath.Join(root, start)
		}
	}
	model := ThreatModel{Languages: map[string]int{}}
	perKind := map[string]int{}
	perFile := map[string]int{}

	err := filepath.WalkDir(start, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() {
			if path != start && (skipDirs[d.Name()] || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		lang, ok := languageByExt[strings.ToLower(filepath.Ext(path))]
		if !ok {
			return nil
		}
		if model.Files >= maxModelFiles {
			model.Truncated = true
			return filepath.SkipAll
		}
		model.Files++
		model.Languages[lang]++
		if isThreatTestFile(lang, root, path) {
			return nil
		}
		rules := signalRulesFor(lang)
		if len(rules) == 0 {
			return nil
		}
		scanSignals(&model, perKind, perFile, root, path, rules)
		return nil
	})
	if err != nil {
		return model, err
	}

	for file := range perFile {
		model.Hotspots = append(model.Hotspots, file)
	}
	sort.Slice(model.Hotspots, func(i, j int) bool {
		a, b := model.Hotspots[i], model.Hotspots[j]
		if perFile[a] != perFile[b] {
			return perFile[a] > perFile[b]
		}
		return a < b
	})
	if len(model.Hotspots) > maxHotspotsShown {
		model.Hotspots = model.Hotspots[:maxHotspotsShown]
	}
	deriveBoundaries(&model, perKind)
	return model, nil
}

// isThreatTestFile reports whether a file is ordinary test code (including
// proof tests) that should not be analyzed as a production entry point.
func isThreatTestFile(lang, root, path string) bool {
	base := filepath.Base(path)
	lowerBase := strings.ToLower(base)
	slash := filepath.ToSlash(path)
	lowerSlash := strings.ToLower(slash)
	if strings.Contains(lowerSlash, "/__tests__/") || strings.Contains(lowerSlash, "/testdata/") {
		return true
	}
	switch lang {
	case "go":
		return strings.HasSuffix(lowerBase, "_test.go")
	case "python":
		return strings.HasPrefix(lowerBase, "test_") || strings.HasSuffix(lowerBase, "_test.py")
	case "javascript", "typescript":
		return jsTestFileName(lowerBase)
	case "ruby":
		return strings.HasSuffix(lowerBase, "_test.rb") || strings.HasSuffix(lowerBase, "_spec.rb")
	case "php":
		return strings.HasSuffix(filepath.Base(path), "Test.php")
	case "java", "kotlin":
		return strings.HasSuffix(filepath.Base(path), "Test.java") || strings.HasSuffix(filepath.Base(path), "Tests.java") ||
			strings.HasSuffix(filepath.Base(path), "Test.kt") || strings.HasSuffix(filepath.Base(path), "Tests.kt")
	case "csharp":
		return strings.HasSuffix(filepath.Base(path), "Test.cs") || strings.HasSuffix(filepath.Base(path), "Tests.cs")
	case "rust":
		rel, err := filepath.Rel(root, path)
		if err == nil {
			rel = filepath.ToSlash(rel)
			if strings.HasPrefix(rel, "tests/") {
				return true
			}
		}
		return strings.HasSuffix(lowerBase, "_test.rs")
	case "swift":
		return strings.HasSuffix(filepath.Base(path), "Test.swift") || strings.HasSuffix(filepath.Base(path), "Tests.swift")
	case "dart":
		return strings.HasSuffix(lowerBase, "_test.dart")
	case "elixir":
		return strings.HasSuffix(lowerBase, "_test.exs")
	case "zig":
		return strings.HasSuffix(lowerBase, "_test.zig") || strings.HasSuffix(filepath.Base(path), "Test.zig")
	case "solidity":
		return strings.HasSuffix(filepath.Base(path), "Test.sol") || strings.HasSuffix(filepath.Base(path), "Tests.sol") ||
			strings.HasSuffix(lowerBase, ".t.sol")
	case "lua":
		return strings.HasSuffix(lowerBase, "_spec.lua") || strings.HasSuffix(lowerBase, "_test.lua")
	case "bash":
		return strings.HasSuffix(lowerBase, ".bats")
	case "c":
		return strings.HasSuffix(lowerBase, "_test.c") || strings.HasSuffix(base, "Test.c") || strings.HasSuffix(base, "Tests.c")
	case "cpp":
		return isCppTestFileName(base, lowerBase)
	case "scala":
		return strings.HasSuffix(base, "Test.scala") || strings.HasSuffix(base, "Tests.scala") || strings.HasSuffix(base, "Spec.scala")
	case "groovy":
		return strings.HasSuffix(base, "Test.groovy") || strings.HasSuffix(base, "Tests.groovy") || strings.HasSuffix(base, "Spec.groovy")
	case "fsharp":
		return strings.HasSuffix(base, "Test.fs") || strings.HasSuffix(base, "Tests.fs")
	case "vbnet":
		return strings.HasSuffix(lowerBase, "test.vb") || strings.HasSuffix(lowerBase, "tests.vb")
	case "perl":
		return strings.HasSuffix(lowerBase, ".t")
	case "r":
		return (strings.HasPrefix(lowerBase, "test-") || strings.HasPrefix(lowerBase, "test_")) && strings.HasSuffix(lowerBase, ".r")
	case "julia":
		return strings.HasPrefix(lowerBase, "test_") || strings.HasSuffix(lowerBase, "_test.jl")
	case "powershell":
		return strings.HasSuffix(lowerBase, ".tests.ps1") || strings.HasSuffix(lowerBase, ".test.ps1")
	case "erlang":
		return strings.HasSuffix(lowerBase, "_tests.erl") || strings.HasSuffix(lowerBase, "_test.erl")
	case "clojure":
		return strings.HasSuffix(lowerBase, "_test.clj") || strings.HasSuffix(lowerBase, "_test.cljc")
	case "nim":
		return strings.HasPrefix(lowerBase, "test_") || strings.HasSuffix(lowerBase, "_test.nim")
	case "crystal":
		return strings.HasSuffix(lowerBase, "_spec.cr")
	case "haskell":
		return strings.HasSuffix(base, "Spec.hs") || strings.HasSuffix(base, "Test.hs") || strings.HasSuffix(base, "Tests.hs")
	case "html":
		return strings.HasSuffix(lowerBase, ".test.html") || strings.HasSuffix(lowerBase, "_test.html") || strings.HasSuffix(base, "Test.html")
	case "css":
		return strings.HasSuffix(lowerBase, ".test.css") || strings.HasSuffix(lowerBase, "_test.css") || strings.HasSuffix(base, "Test.css")
	default:
		return false
	}
}

func scanSignals(model *ThreatModel, perKind, perFile map[string]int, root, path string, rules []signalRule) {
	info, err := os.Stat(path)
	if err != nil || info.Size() > maxScannedBytes {
		return
	}
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	rel, relErr := filepath.Rel(root, path)
	if relErr != nil {
		rel = path
	}
	rel = filepath.ToSlash(rel)

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), maxScannedBytes)
	line := 0
	for scanner.Scan() {
		line++
		text := scanner.Text()
		trimmed := strings.TrimSpace(text)
		if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "#") ||
			strings.HasPrefix(trimmed, "/*") || strings.HasPrefix(trimmed, "*") {
			continue
		}
		for _, rule := range rules {
			if !rule.pattern.MatchString(text) {
				continue
			}
			perKind[rule.kind]++
			perFile[rel]++
			if perKind[rule.kind] > maxSignalsPerKind {
				model.Truncated = true
				continue
			}
			sig := Signal{Kind: rule.kind, File: rel, Line: line, Detail: clip(trimmed, 120)}
			if rule.entry {
				model.EntryPoints = append(model.EntryPoints, sig)
			} else {
				model.Sinks = append(model.Sinks, sig)
			}
		}
	}
}

func deriveBoundaries(model *ThreatModel, perKind map[string]int) {
	add := func(kind, text string) {
		if perKind[kind] > 0 {
			model.Boundaries = append(model.Boundaries, text)
		}
	}
	add("http-handler", "Network clients to HTTP handlers: every request header, path, query and body is attacker-controlled.")
	add("websocket-or-rpc", "Remote peers to RPC or websocket endpoints: message contents and origin are attacker-controlled.")
	add("cli-args", "Command-line callers to argument parsing: arguments may come from scripts that relay untrusted text.")
	add("environment", "Process environment to configuration: usually operator-controlled, attacker-controlled in shared CI or wrapper scripts.")
	add("file-read", "Files on disk to the program: contents and names may be written by another user or an earlier, less trusted step.")
	add("deserialization", "Serialized input to decoders: shape, size and nesting are attacker-controlled when the source is.")
	add("archive-extract", "Archives to the filesystem: entry names and link targets are attacker-controlled.")
	add("outbound-request", "Program to remote hosts: a URL built from input can reach internal addresses.")
	add("command-exec", "Program to operating-system commands: any attacker data in the command line is a risk.")
	add("sql-query", "Program to database: queries built from strings carry input into the query language.")
	add("dynamic-eval", "Program to an evaluator: input reaching eval/exec becomes code execution.")
	add("template-injection", "Program to a template engine: input rendered as a template can execute or read data.")
	add("client-input", "Browser-side inputs (form fields, URL fragments, storage, postMessage) are attacker-controlled in HTML/CSS/JS.")

	model.Assumptions = append(model.Assumptions,
		"Signals are pattern matches per language, not data-flow results: a sink with no attacker path is not a vulnerability.",
		"Only proof tests in "+SupportedProofLanguages()+" can be verified; other languages are listed but their findings stay unconfirmed.")
	if !hasSupportedProofLanguage(model.Languages) {
		model.Assumptions = append(model.Assumptions, "No source in a supported proof language was found in scope, so no finding can be confirmed.")
	}
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
