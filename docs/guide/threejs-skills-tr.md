# Three.js uzmanlıkları

Atlas, [CloudAI-X/threejs-skills](https://github.com/CloudAI-X/threejs-skills) projesinin MIT lisanslı 18 konu kılavuzunu yerleşik uzmanlık olarak sunar. Adlar `threejs-fundamentals`, `threejs-geometry`, `threejs-materials`, `threejs-lighting`, `threejs-textures`, `threejs-animation`, `threejs-loaders`, `threejs-shaders`, `threejs-postprocessing`, `threejs-interaction`, `threejs-performance`, `threejs-react-three-fiber`, `threejs-asset-pipeline`, `threejs-webxr`, `threejs-labels`, `threejs-physics`, `threejs-audio` ve `threejs-exporters` biçimindedir. Kaynak MIT lisansı gömülü ortak `atlas://skills/THREEJS-SKILLS-LICENSE.txt` dosyasındadır. Bu kılavuzlar API ve iş akışı bilgisidir; çalışma zamanında Three.js paketini otomatik kurmaz veya yükseltmez.

Kurulu Atlas komutuyla listeleyin ve bir kılavuzu inceleyin:

```sh
atlas skill list --json
atlas skill show threejs-lighting
```

Bir sahneye gölge eklenmesini istemek `threejs-lighting`, GLB yüklemeyi istemek `threejs-loaders`, darboğaz incelemesi istemek `threejs-performance` uzmanlığını kullanmak için doğal örneklerdir. Oturum içindeki `workflow` aracında `expertise` eylemiyle `list`, `load` ve `unload` kullanılabilir; `load` için `expertise_name` olarak örneğin `threejs-lighting` verilir. `threejs-worlds` Atlas'ın kendi sahne ve QA kılavuzudur ve bu uzmanlıklarla birlikte kullanılabilir.

Bir uzmanlığı atlasrc içinde kapatmak için:

```bash
option disable-skill threejs-lighting
```

JSON yapılandırmasında karşılığı `{"options":{"disabled_skills":["threejs-lighting"]}}` şeklindedir. Kapalı uzmanlık etkin katalogdan ve modele sunulan listeden çıkar. `atlas skill list --json` onu `enabled: false` ile göstermeye devam eder; `atlas skill show` keşfedilmiş içeriği yine inceleyebilir. Proje veya kullanıcı düzeyindeki aynı adlı bir skill yerleşik sürümü gölgeleyebilir; kullanılan kökeni liste çıktısından kontrol edin.

## Three.js sürümleri

Upstream kılavuzları **Three.js r188 (`three@0.188`)** hedefler. Atlas cinematic örneğinin yerel `third_party/three` dağıtımı ise **r187 (`three@0.187.0`)** kullanır. Bunlar birbirinin yerine otomatik geçmez: mevcut projenin paket sürümünü ve gerçek renderer'ını kontrol edin, r188'e özgü API veya addon örneklerini r187 ortamında çalıştırmadan önce sürüm uyumluluğunu doğrulayın. Yükseltme gerekiyorsa uygulamanın Three.js paketini ve addon'larını birlikte, açıkça güncelleyin; yalnız import yolunu değiştirmek sürümü yükseltmez. Upstream WebGL örnekleri ile WebGPU/TSL örnekleri farklı renderer gerektirebilir. Daha fazla ayrıntı için [upstream README](https://github.com/CloudAI-X/threejs-skills#readme) ve Atlas `threejs-worlds` kılavuzuna bakın.

Kaynak commit ve dosya karmaları, gömülü `threejs-upstream-manifest.json` içinde tutulur. Kurulu kılavuzlar upstream metnine Atlas sürüm uyumluluğu notu ekler; lisans metni ortak gömülü dosyada korunur. Bir beceri Atlas dışına tek başına dağıtılırsa bu ortak MIT lisans metnini de dağıtıma dahil edin.
