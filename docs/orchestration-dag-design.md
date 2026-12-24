# Orchestration DAG motoru — ayrıntılı tasarım önerisi

Bu belge, agentic mimari önerisindeki **4 numaralı** "Orchestration DAG
motoru" maddesini ayrıntılı açıklar. Diğer maddeler (tamamlanmış olan spec
spine, completion pipeline, run ledger, phase routing ve kapalı öğrenme
döngüsü) bu motorun çalışacağı çekirdek katmanı sağlar.

## Amaç

Atlas'ta çoklu-ajan çalışması bugün birbirinden bağımsız yollarla yapılıyor:
`swarm` (board + worker'lar), `delegate` / `orchestrate` (paralel ajan
çağrısı), `debate`, `teams` (mailbox), `agent batch` (kalıcı satırlar),
`architect_edit` (planlayıcı/düzenleyici ayrımı), `contract_alternatives`
(alternatif worktree yarışı) ve out-of-process `daemon` iş kuyruğu. Hepsi
lease, bütçe, iptal, yeniden deneme, izolasyon ve kalıcılık ihtiyaçlarını
kendi içinde tekrar ediyor. Tek bir **görev grafiği (DAG) çalıştırıcısı**
bunları aynı sözleşmeye taşır; politika ve gözlemlenebilirlik tek noktada
toplanır.

## Temel model

```
Plan / Spec / kullanıcı isteği
        │  (requirement_id'ler düğümlere bağlanır)
        ▼
   Orchestration DAG (TaskGraph)
   ┌─────────────┐     ┌─────────────┐     ┌──────────────┐
   │ agent node  │────►│ verify node │────►│ human node   │
   └─────────────┘     └─────────────┘     └──────────────┘
          │                  │
          ▼                  ▼
     artifact/evidence  gate verdict
```

### Düğüm tipleri

| Tip | Girdi | Çıktı | Örnek |
| --- | --- | --- | --- |
| `agent` | rol, prompt, bağlam paketi, izin kümesi | mesaj + artifact ref'leri | `coder`, `review`, `explore` |
| `tool` | araç adı + parametreler | araç sonucu + artifact | `test_run`, `git_diff` |
| `verify` | kanıt gereksinimleri, komutlar | typed verdict (`pass/fail/unverified`) | completion pipeline aşaması |
| `human` | karar sorusu + beklenen çıktı | onay/ret + gerekçe | plan/spec approve, `ask_user` |
| `fanout` / `join` | alt grafik referansı | birleştirilmiş sonuç | `orchestrate`, `debate` |

Her düğüm şu ortak alanları taşır: `id`, `type`, `role`, `depends_on`,
`requirement_ids[]`, `inputs` (artifact ref), `budget` (token/süre/maliyet),
`isolation` (none/worktree/container), `permissions`, `retry`, `timeout`,
`idempotency_key`.

### Kenarlar ve veri akışı

- Bağımlılık kenarları DAG sırasını belirler; döngü kabul edilmez.
- Veri kenarları hangi artifact/özetin hangi düğüme bağlam olarak
  gideceğini tanımlar; varsayılan minimum aktarım (yalnız gerekli
  artifact ref'leri ve özet) olur.
- Her düğüm çıktısı `ArtifactStore`'a yazılır (CAS); düğümler birbirine
  ham metin değil ref taşır. Bu, bağlam bütçesini ve izlenebilirliği korur.

## Çalıştırma semantiği

1. **Admission**: grafik doğrulanır (döngü, sahipsiz dosya çakışması,
   eksik izin, bütçe). Onay politikası plan/spec approval ile aynı
   mekanizmayı kullanır.
2. **Zamanlama**: hazır düğümler (bağımlılıkları tamamlanmış) eşzamanlılık
   limiti ve çakışan `owned_paths` kurallarıyla dalgalar halinde çalışır.
3. **Lease ve sahiplik**: her düğüm kalıcı bir lease alır
   (`daemon` iş defteriyle aynı SQLite tablosu). Çökme sonrası yeniden
   başlatmada lease süresi dolan düğüm `interrupted` olarak işaretlenir ve
   açık bir kurtarma politikası olmadan otomatik yeniden oynatılmaz.
4. **Bütçe ve iptal**: düğüm bütçesi token/maliyet/süre; bütçe aşımı
   düğümü `blocked`a çeker, üst grafik bütçeyi toplar. İptal yayılır ama
   yan etkisi belirsiz eylemler `unknown effect` olarak kalır.
5. **Yeniden deneme**: yalnız idempotent veya `idempotency_key` taşıyan
   düğümler otomatik yeniden denenir; yan etkili eylemlerde açık onay.
6. **Doğrulama**: `verify` düğümleri completion pipeline'ı çağırır; typed
   verdict ve requirement satırları grafik durumuna yazılır. Bir düğümün
   "bitti" demesi yeterli değildir — kanıt zorunludur.
7. **İnsan kapıları**: `human` düğümleri TUI/desktop dialog veya headless
   policy dosyası üzerinden onay alır; red durumunda dal yeniden
   planlanabilir.

## Kalıcılık ve gözlemlenebilirlik

- **Kalıcı grafik durumu**: SQLite'ta `task_graph`, `task_node`,
  `node_attempt`, `artifact`, `lease` tabloları; her geçiş append-only
  olay olarak yazılır (`node_started`, `node_finished`, `verdict_recorded`).
- **Run ledger entegrasyonu**: düğüm başlangıç/bitiş ve verdict olayları
  oturum ledger'ına bağlanır; `atlas session ledger` bir grafik çalıştırmasını
  düğüm düğüm gösterir.
- **Trace**: her düğüm `phase_route`/`gate`/`cost` metriklerini paylaşılan
  trace'e yazar; `atlas stats harness` grafik başarı oranı, düğüm başına
  maliyet/gecikme ve tekrar deneme sayısını raporlar.
- **Replay/fork**: grafik anlık görüntüsü belirli bir düğümden klonlanabilir;
  tamamlanmış düğümlerin artifact'leri yeniden kullanılır, yalnız seçilen
  alt ağaç yeniden çalışır.

## Mevcut yeteneklerle eşleme

| Bugünkü yol | DAG karşılığı |
| --- | --- |
| `swarm` | lead `agent` düğümü + worker alt düğümleri + paylaşılan `board` artifact'ı |
| `delegate` / `orchestrate` | tek `fanout`/`join` alt grafiği; her ajan `agent` düğümü |
| `debate` | `fanout` (iki pozisyon) → `join` (jüri/hakem düğümü) |
| `teams` mailbox | düğüm posta kutusu (mesajlar artifact ref'leriyle kalıcı) |
| `agent batch` | aynı şablonun parametreli fanout'u; satır başına lease |
| `architect_edit` | `plan` düğümü → `implement` düğümü; sahiplik kısıtları |
| `contract_alternatives` | aynı hedefe yarışan N `agent` düğümü + `verify` seçici |
| `daemon` job kuyruğu | aynı lease/scheduler altyapısı; DAG bir job türü |

## Aşamalı uygulama planı

1. **Şema ve saf çalıştırıcı**: `internal/taskgraph` paketi — DAG doğrulama,
   topolojik dalgalar, düğüm durum makinesi, saf fonksiyonlarla test.
2. **Kalıcı store + lease**: `engineering`/`daemon` SQLite tabloları,
   atomik claim, crash recovery, bütçe muhasebesi.
3. **Adaptörler**: `swarm`, `delegate`, `orchestrate` çağrılarını DAG
   düğümlerine çeviren ince katmanlar; eski araç imzaları korunur.
4. **Completion entegrasyonu**: `verify` düğümü mevcut completion
   pipeline'ını çağırır; spine satırları düğüm kanıtına bağlanır.
5. **CLI/UI**: `atlas graph run/status/replay`, trace ve ledger görünümü,
   desktop Mission Control paneli.
6. **Kapatma**: eski ayrı yollar emekliye ayrılır; politika ve metrikler
   tek motorda toplanır.

## Riskler ve sınırlar

- Aşırı soyutlama: basit tek adımlı işler DAG'a zorlanmamalı; motor opt-in
  olmalı ve mevcut tek-ajan yolunu bozmamalı.
- Yan etkilerin tam-olmama garantisi: lease + idempotency key olmadan
  "exactly once" iddia edilmemeli; belirsiz efektler açık obligation kalır.
- Sahiplik çakışmaları: paralel düğümler aynı dosyayı yazamaz; plan
  `owned_paths` doğrulaması DAG admission'da tekrar kullanılmalı.
- Bütçe sızıntısı: alt grafikler ve jüri çağrıları üst bütçeye sayılmalı;
  trace maliyet muhasebesi tek noktadan yapılmalı.
