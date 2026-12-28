# 3D üretim yetenek matrisi

Aşağıdaki komutlar `export-cinematic` ile çıkarılan `blender/` ve `cinematic/`
dizinlerini varsayar. Blender betiklerini `blender --background --python-exit-code 1
--python blender/BETİK -- ...` ile çalıştırın; `--help` tam seçenekleri gösterir.
Modelleme ve export seçilen gerçek kaynağı gerektirir. Satırdaki test, yöntemin
istenen sahne için başarılı olduğunun yerine geçmez; sonuç ayrıca incelenmelidir.

| Teknik | Araç veya API | Doğrulama ve sınır |
| --- | --- | --- |
| High Poly | `atlas_modeling.py --source S --object O --output D --subdivision 2` | `test_modeling.py`; gerçek kaynak ve yakın siluet gerekir; poligon sayısı kalite garantisi değildir. |
| Hard Surface | `atlas_modeling.py` bevel ve weighted normals; Blender canlı modelleme | `test_modeling.py`; birleşim ve açıklıkları yakından inceleyin, tasarım otomatik oluşmaz. |
| Organic | `atlas_modeling.py --voxel-size ... --smooth-iterations ... --detail ...` | `test_modeling.py`; bu yüzey işlemleri anatomik tasarım sağlamaz. |
| Procedural Architecture | `architectural.mjs` ölçülü yapı grameri | `architectural.test.mjs`; kullanıcının mimarisine uyarlayın. |
| Geometry Nodes | `atlas_modeling.py --scatter-object O --scatter-density N --scatter-seed N` | `test_modeling.py` kayıtlı dağıtım ağını yeniden açar; genel amaçlı node yazarı değildir. |
| Subdivision | `atlas_modeling.py --subdivision N` | `test_modeling.py`; yüzey ve hesaplanan topolojiyi kontrol edin. |
| Bevel | `atlas_modeling.py --bevel M` veya `atlas_asset_pipeline.py --bevel M` | `test_modeling.py`; ölçü ve kesişimler görsel doğrulanmalı. |
| Sculpting | `atlas_modeling.py --voxel-size ... --smooth-iterations ... --detail ...` | `test_modeling.py`; voxel/yer değiştirme işlemi etkileşimli heykel veya anatomi üreticisi değildir. |
| Photogrammetry | `python atlas_photogrammetry.py --images DIR --cameras K.json --out DIR --max-depth M`, isteğe bağlı `--blender EXE` | `test_photogrammetry.py`; Python, OpenCV, NumPy ve SciPy, düzeltilmiş görüntüler ve bilinen iç parametreler gerekir; iki görüntü için bilinen metre baz çizgisiyle poz kestirimi veya verilen pozlar kullanılabilir. Otomatik iç kalibrasyon yok. |
| UV Unwrap | `atlas_modeling.py --uv` (Smart UV) | `test_modeling.py`; ada kalitesi ve dikişleri elle kontrol edin. |
| Texture Baking | `atlas_normal_bake.py --source S --high H --low L --output DIR` | `test_bake_maps.py` ve gerçek yüksek/düşük mesh kontrolü; tangent normal, albedo ve AO desteklenir, roughness/metal bake desteklenmez. |
| Retopology | `atlas_modeling.py --quadriflow FACES` | `test_modeling.py`; QuadriFlow ve shrinkwrap sonucu ayrıca kenar akışı/siluet denetimi ister. |
| World Dressing | `createWorldDressing` ve `validatePlacement` | `world-dressing.test.mjs`, `asset-browser-check.mjs`; sahneye özgü arazi, engel ve yollar verilmelidir. |
| Environmental Storytelling | `createWorldDressing` cluster/story ve yıpranma örnekleri | `asset-browser-check.mjs` gerçek mill PNG'si; anlatı ve sahne bağlamını insan inceler. |
| Modular Asset System | `assets/dressing-catalog.json` crate/barrel manifestleri, metre çapa ve ankrajları | `asset-browser-check.mjs`; örnekler her sahnenin yerine geçmez. |
| LOD | `atlas_asset_pipeline.py --ratios ...`; `asset-library.mjs` | `asset-library.test.mjs`, `asset-browser-check.mjs` üç mesafede; siluet farklarını görüntüde kontrol edin. |
| Mesh Decimation | `atlas_asset_pipeline.py --ratios 1,0.5,0.25` | Pipeline manifest üçgenleri ve tarayıcı doğrulaması; agresif azaltma detay kaybettirebilir. |
| Asset Library | `createAssetLibrary().load(manifestURL)`, `instantiate`, `dispose`; `asset-studio.html` | `asset-library.test.mjs`, `asset-browser-check.mjs`; yalnız mevcut, lisansı ve manifesti bilinen yerel GLB. |

`atlas_pbr_materials.py` mevcut UV'li ahşap/metal yüzeyler için paketli
albedo, roughness ve normal görüntüleri üretir; Blender `bpy` ve NumPy gerekir.
`forest.mjs` katmanlı alpha cutout ağaçları dört instanced çizim çağrısında oluşturur; `river-bank.mjs` PBR kaya GLB varyantlarını örnekler. Kayalar bu sürümde tek çözünürlüktür; tekerleğin üç LOD seviyesi vardır. `asset-browser-check.mjs` aynı kadrajda render geçişlerinin üçgen sayısını raporlar; açıkça istenen bir bütçe varsa onu denetler.

`world-dressing.mjs` tekrarlanan GLB sahnelerini kaynaklarını paylaşarak
örnekler, aşınma yüzeylerini GPU instancing ile çizer ve kaynakları dispose eder.
Yakın konumlar, yaya yolları ve engeller çakışırsa reddedilir; eğim bilgisi yalnızca ankraj noktasında
arazi örnekleyicisinden alınır. Dünyanın veya varlığın eksik dosyası, ortam
bağımlılığı ya da başarısız kontrolü tamamlanmış diye raporlanmaz.




