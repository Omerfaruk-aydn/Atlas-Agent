# Three.js için görsel yönlendirme ve sahne analizi

Bu belge, kullanıcının sağladığı gözlemleri üretim kararlarına çevirir. Video
kaynakları veya kaynak kodu bu belge hazırlanırken incelenmemiştir; anlatılan
teknikler ve sayılar bağımsız olarak doğrulanmış uygulama iddiaları değildir.
Sayılar üretimin ölçeğini anlatan örneklerdir, hedef veya başarı ölçütü değildir;
zaman damgaları yaklaşıktır.

Her sahne için önce istenen mekânı ve çekim amacını tanımlayın; geometri,
malzeme, ışık ve kamera kararlarını bunun etrafında kurun. Referans amaçlı bir
örneği kullanıcının sahnesi olarak teslim etmeyin. Ekran görüntülerini aynı
zaman, kamera, çözünürlük ve pozlamayla önce/sonra karşılaştırın; yalnızca
etkinin gerçekten ilgili yüzey veya bölgede görülmesi iyileşmedir.

## Gözlemler ve Atlas için kararlar

1. **Kale (00:12–18 yüzey, 19–23 ışık, 24–28 su, 30–33 lens, 34–36 hareket).**
   Taş, aydınlatma, su ve son kamera etkileri ayrı katmanlar olarak anlatılır.
   Atlas'ta taşın ölçüsünü, derzleri ve ışık yönünü önce kurun; suyu, lensi
   ve hareketi sonra ekleyin. Sahne kuru veya su görünmüyorsa yansımayı sırf
   teknik gösteri için eklemeyin.
2. **Japon kalesi (00:06–32).** Prosedürel mimari, erozyon, örneklenmiş bitki,
   PBR, yüzey kusurları, altın saat, dolaylı ışık, AO, yaprak geçirgenliği,
   Fresnel, hacimsel ışık, rüzgâr ve atmosferik perspektif aktarılır. Atlas'ta
   ölçülü mimariyi ve çevre katmanlarını oluşturup bitkileri örnekleyin. Yüksek
   maliyetli hacimsel efektleri küçük veya görünmeyen alanlarda kullanmayın.
3. **Çöl araçları (00:06–39).** Yüzey yer değiştirmesi, Blender modeli, normal
   ve PBR haritaları, gölge, atmosfer, spline hareketi, toz ve renk düzeni
   anlatılır. Atlas'ta araç siluetini gerçek modelle çözün, yolu ve kamerayı
   ayrı eğrilerle yönetin. Uzak veya düz açılı yüzeylerde gereksiz displacement
   kullanmayın; normal haritası dış silueti değiştirmez.
4. **Islak yarış (00:06–41).** Asfalt gürültüsü, normal, pürüz, temas, yağmur,
   ekran uzayı yansıması, hareket bulanıklığı, Fresnel, sis ve ACES anlatılır.
   Atlas'ta ıslaklık maskesiyle renk ve pürüzü birlikte değiştirin, çizgilerin
   perspektifini kontrol edin. Ekran dışı nesneleri SSR'nin yansıtacağını
   varsaymayın; kamera veya hız gerektirmiyorsa hareket bulanıklığı eklemeyin.
5. **Pazar (00:02–08).** Meydan, anlatıda 38 tezgâh, evler, malzemeler,
   29.798 ampul, kar ve pusla büyür. Atlas'ta önce meydanın dolaşımını ve ana
   siluetleri kurun, tekrar eden öğeleri örnekleyin ve ışıkları bütçeleyin.
   Bu sayıları zorunlu hedef saymayın; yoğunluk kadrajın gereğine bağlıdır.
6. **Ejderha (00:07–31).** Doku, gölge, normal, kanat geçirgenliği, düzlem
   yansıması, kostik, sis ve emisyon anlatılır. Atlas'ta önce okunur anatomi ve
   kanat yüzeyi üretin; su veya ışıkla ilişkili etkileri konumlarına bağlayın.
   Bloom'u gerçek aydınlatma veya eksik geometri yerine kullanmayın.
7. **Beş araç (00:10–47).** Sculta, Explainer Video, Claude Animation Skills,
   Blender Skills ve Blender MCP tanıtımları aktarılır. Araç vaatleri burada
   doğrulanmış değildir. Atlas için genel iş akışı modelle, kontrol et ve sonra
   hareketlendir biçimindedir; gerekli entegrasyon yoksa varmış gibi davranmayın.
8. **Kış treni (00:00–17).** Ray, travers, balast ve kemer köprünün tek renkli
   kurulumu, ardından banketlerde kar birikimi; vagona bağlı bakış, yakında
   hızlı kar ve uzakta puslu orman; sinyal ve kulübe ölçek verir. Atlas'ta kamera
   bağlantısını ve parçacıkların derinlik katmanlarını ayrı yönetin. Kamera
   hareketi istenmeyen sabit çekime zorla araç bağlantısı eklemeyin.
9. **İç mekân treni (00:03–21).** Form ve düz renk üzerine pirinç, boya, cam,
   gece lambaları; dışarıda kar, içeride buhar/toz ve kontrollü parlama anlatılır.
   Atlas'ta iç ve dış atmosferi ayrı hacimlerde tutun; sıcak lambaların kaynak
   geometrisi olsun. Alan derinliği yüzey detayını gizliyorsa azaltın.
10. **Garaj (00:03–20).** Anlatı 87 kutudan duvar, kapı ve fiyonk; sonra gece,
    kar, 220 ampul, açılan kapı ve araç kurar. Atlas'ta parça hiyerarşisi ve
    kapı pivotunu sahnenin başında belirleyin. Görünmeyen ampullerin her biri
    için ayrı dinamik ışık kullanmayın.
11. **Meydan ağacı (00:04–25).** Konilerden anlatıda 425 dal, kabuk ve iğne
    yaprak, 207 süs ve 764 ampul oluşur; pencerelerin karanlığı ile ışık sırası
    vurgulanır. Atlas'ta ağacın siluetini ve ışık zaman çizelgesini önce
    doğrulayın. Bir sayıya ulaşmak için okunmayan geometri eklemeyin.
12. **Kulübe (00:00–22).** Gürültü displacement, prosedürel yapı, bitki, PBR,
    gölge ve yaklaşık 11. saniyede su geçişi; 16–17. saniyelerde pencereler,
    duman, su spreyi ve ateşböcekleri anlatılır. Atlas'ta bu olayları tek bir
    zaman çizelgesine bağlayıp her geçişi ayrı kareyle doğrulayın. Kullanıcı
    sahnesinde istenmeyen efektleri otomatik eklemeyin.
13. **Çöl otomobilleri (00:06–40).** Gürültü, normal ve pürüz; AO, yumuşak
    gölge, bayrakta ters ışık, düzlem yansıma, kostik, Fresnel, toz ve ACES
    anlatılır. Atlas'ta bayrağın ışık yönünü ve yüzeyin ıslak olup olmadığını
    planlayın. Kuru kumda yalnızca teknik çeşitlilik için su kostiği eklemeyin.
14. **Gökyüzü tapınağı (00:06–42).** SDF kayalık, prosedürel mimari, bitki,
    ölçek aksesuarları, akış haritası, sis, dolaylı ışık, hacimli bulut ve
    kolonlar arası hüzmeler anlatılır. Atlas'ta yakın/orta/uzak katmanları ve
    yapının ölçeğini oluşturun. Sis ve hüzmeleri tapınak siluetini okunmaz
    yapacak kadar yoğunlaştırmayın.

## İlk gözlemdeki 35 ekran etiketi

Kullanıcının bildirdiği sıra korunmuştur: rastgele desen; üç yönlü kaplama;
normal haritası; paralaks derinlik; doku karışımı; detay dokusu; pürüz haritası;
metal haritası; yumuşak gölge; temas gölgesi; köşe karartması; seken ışık;
yarı saydam yaprak; ışık hüzmeleri; yaprak gölgesi; düzlem yansıması; ekran
yansıması; ışık kırılması; suyun rengi; su altı ışıkları; kıyı köpüğü; Fresnel
kenar ışığı; hacimli sis; parlama; yer sisi; film tonlaması; renk düzeltme;
alan derinliği; kenar yumuşatma; renk sapması; köşe gölgesi; rüzgâr; yüzey
izleri; kalite ayarı; parçacıklar.

## Uygulama sınırları

Normal haritası küçük yüzey yönlerini değiştirir; dış silueti değiştirmez. AO
temas ve yakın çevredeki kararmayı destekler; ışığın oluşturduğu yönlü gölgenin
yerini almaz. Bloom parlak pikselleri yayar; sahneyi aydınlatan bir ışık
kaynağı değildir. Önce geometri, gerçek ışık ve gölgeleri doğrulayın; sonra
bu efektleri ölçülü kullanın. Her aşamada aynı sabit kadrajı koruyup sonucu
karşılaştırın ve kullanıcıya gerçekten çalıştırılmış testleri bildirin.
