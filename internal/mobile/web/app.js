"use strict";
(() => {
  const T = {
    en: {
      help: "How pairing works", back: "Back", more: "More", settings: "Settings", search: "Search chats", chats: "Chats",
      pair_title: "Connect to your computer", pair_help: "Atlas on your computer shows a QR code with /mobile. Scanning it opens this page with a one-time link. Your computer shows the same six-digit code; accept only if both match.",
      pair_need_qr: "Open the pairing QR code in Atlas on your computer and scan it with this phone.",
      pair_step_open: "In Atlas on your computer, type /mobile.", pair_step_scan: "Scan the QR code with this phone's camera.", pair_step_compare: "Compare the six-digit code on both screens and accept on the computer.",
      pair_invalid_title: "This QR code can't be used", pair_invalid: "It is invalid, expired or already used. Show a new QR code on your computer and scan it again.",
      pair_intro: "Name this phone. Your computer will show it with a code to compare.", device_name: "Phone name", pair_name_hint: "You can't rename the phone after sending the request.",
      pair_button: "Send connection request", pair_compare: "Check that your computer shows the same code.", your_computer: "Your computer",
      pair_waiting: "Waiting for approval on the computer.", pair_waiting_left: "Waiting for approval on the computer · %s left",
      pair_after: "Once you accept, you can continue your chats from here.", cancel: "Cancel",
      pair_rejected_title: "Pairing declined", pair_rejected: "The request was declined on the computer. To try again, show a new QR code there.",
      pair_expired_title: "Request expired", pair_expired: "The computer did not answer in time. Show a new QR code on the computer and scan it again.",
      pair_cancelled_title: "Request withdrawn", pair_cancelled: "The computer no longer offers this request. Show a new QR code there to pair again.",
      pair_cancel_unsure: "The request could not be withdrawn because the connection failed. It stays visible on the computer until it expires; do not accept it there.",
      pair_again: "Scan a new QR code", pair_network: "Could not reach Atlas. Check the connection and try again.",
      unpaired_title: "This phone was unpaired", unpaired: "Pair again with a new QR code from your computer.",
      expired_title: "Pairing ended", expired: "This phone's access expired or was removed on the computer. Pair again with a new QR code.",
      connected: "Connected", reconnecting: "Connecting…", offline: "Offline",
      list_foot: "Continue chats from your computer here.", today: "Today", yesterday: "Yesterday",
      loading: "Loading chats…", list_error: "Chats could not be loaded.", retry: "Try again", no_tasks: "No chats yet. Chats you start in Atlas on your computer appear here.",
      no_results: "No chats match “%s”.", steps_done: "%d of %d steps done",
      st_running: "Running", st_permission: "Needs permission", st_question: "Question waiting", st_paused: "Paused", st_error: "Error", st_done: "Done", st_ready: "Ready",
      filter_all: "All", filter_running: "Running", filter_waiting: "Waiting",
      copy: "Copy", copied: "Copied", close: "Close", scroll_bottom: "Scroll to bottom",
      voice_input: "Voice input", voice_listening: "Listening…", typing_working: "Atlas is working…",
      chip_continue: "Continue", chip_tests: "Run tests", chip_compact: "Summarize", chip_diff: "Show diff",
      switch_model: "Switch model", model_search: "Search models…", model_empty: "No matching models found.",
      model_switched: "Model switched to %s", model_failed: "Could not switch model",
      effort_label: "Reasoning effort", effort_auto: "Auto", effort_switched: "Effort set to %s",
      slash_commands: "Slash commands", slash_model: "Switch AI model", slash_screen: "Toggle live screen",
      slash_preview: "Take single screenshot", slash_pause: "Pause task", slash_resume: "Resume task",
      slash_refresh: "Refresh conversation", slash_sessions: "Back to conversations", slash_settings: "Open settings",
      slash_review: "Review current changes", slash_test: "Run tests and check errors",
      slash_fix: "Investigate and fix the issue", slash_explain: "Explain how this works",
      slash_compact: "Compact conversation context",
      compacting: "Compacting…", compacted: "Conversation compacted", compact_failed: "Could not compact",
      pause: "Pause", resume: "Resume", stop: "Stop", preview: "Single screenshot", refresh: "Refresh", view: "View",
      message: "Message", attach: "Attach a file", send: "Send", remove_attachment: "Remove attachment",
      prompt_placeholder: "Reply to Atlas…", prompt_offline: "You can type once connected…",
      offline_note: "Messages aren't sent while offline.", sent: "Sent", queued: "Queued after the current run", sending: "Sending…",
      uploading: "Uploading…", upload_failed: "Upload failed", new_messages: "New messages",
      you: "You", atlas: "Atlas", activity: "Activity", working: "Working", elapsed: "Time since your last message",
      edited: "Edited", editing: "Editing", read: "Read", reply_error: "This reply ended with an error.",
      run_error: "Run failed", stop_confirm: "Stop this task now? Running steps are canceled.",
      waiting_permission: "Your answer is needed · Permission", waiting_question: "Your answer is needed · Question", waiting: "Your answer is needed",
      perm_title_file: "Allow a file change", perm_title_command: "Allow running a command", perm_title_web: "Allow web access", perm_title_generic: "Allow “%s”",
      target_file: "File to change", target_command: "Command to run", target_dir: "Working folder", target: "Target", tool_action: "Tool: %s",
      scope_note: "“Allow for this task” applies only to this chat, for the same tool and target.",
      show_changes: "Show changes", hide_changes: "Hide changes", changes_count: "+%d −%d",
      allow: "Allow once", allow_session: "Allow for this task", deny: "Deny", back_to_chat: "Back to chat",
      pending_foot: "Your answer goes straight to the task on your computer.", answer_offline: "You can answer once connected; Atlas will check the request is still pending.",
      perm_allowed: "Allowed", perm_denied: "Denied", stale: "This request is no longer pending — it was answered elsewhere or expired. Showing the latest state.",
      failed: "Request failed", q_title: "How should we continue?", q_multi_lead: "Atlas is waiting for %d answers.", your_answer: "Your answer",
      yes: "Yes", no: "No", note_label: "Anything you want to add?", note_placeholder: "Optional note…", free_placeholder: "Type your answer…",
      submit_answer: "Send answer", cancel_question: "Cancel question", answer_sent: "Answer sent", question_cancelled: "Question cancelled",
      missing_answer: "Answer this question.", missing_answers: "Some questions still need an answer.",
      lost_title: "Connection lost", lost_text: "The screen and messages may be out of date.",
      lost_network: "This phone is offline.", lost_computer: "Atlas on your computer can't be reached. The computer may be asleep or Atlas may be closed.",
      unverified: "Status can't be verified", last_update: "Last update %s", keep_open: "Keep Atlas open on your computer.", retry_stopped: "Automatic retries stopped.",
      paused_card: "Task paused", paused_text: "Atlas will continue when you resume it.",
      this_phone_group: "This phone", paired_on: "Paired %s", appearance: "Appearance", theme: "Theme", theme_light: "Light", theme_dark: "Dark", theme_system: "System",
      notifications_group: "Notifications", notifications: "Questions and permission requests",
      notify_note: "Alerts appear while Atlas is open. Browser notifications are used when allowed. There are no background (push) notifications.",
      notify_unsupported: "This browser can't show Atlas notifications here. Open Atlas to see questions and permission requests.",
      notify_denied: "The browser blocked notifications for this page. You can allow them in browser settings.",
      previews: "Screen viewing", previews_on: "On for this phone", previews_off: "Off for this phone", previews_unavailable: "Not available on this computer",
      previews_off_note: "On your computer, open /mobile, select this phone and press P to enable screen viewing.", previews_on_note: "Open Live screen with the screen button in a chat.",
      connection: "Connection", certificate: "Certificate", certificate_note: "SHA-256 fingerprint of this computer's certificate. It should match the one shown in /mobile on your computer.",
      tailscale_note: "Connected through Tailscale Funnel with a certificate your browser already trusts. Keep the computer on and awake; Funnel has bandwidth limits.",
      install_group: "Home Screen", install_row: "Add to Home Screen",
      ios_step1: "Open this page in Safari.", ios_step2: "Tap Share, then Add to Home Screen.", ios_step3: "Leave Open as Web App on if shown, then tap Add.",
      android_step1: "Open this page in Chrome.", android_step2: "Tap ⋮, then Add to Home screen or Install app.", android_step3: "Confirm with Install or Add.",
      install_note: "Open Atlas from the new icon. If pairing is requested again, scan a fresh QR code from /mobile on your computer.",
      install_ios_summary: "In Safari, tap Share, then Add to Home Screen.", install_android_summary: "In Chrome, tap ⋮, then Add to Home screen.", installed: "Atlas is open from your Home Screen.",
      sign_out: "Unpair this phone", sign_out_confirm: "This phone will lose access to this computer. Other paired phones are not affected. Pairing again needs a new QR code.",
      sign_out_yes: "Unpair", version: "Atlas Remote %s", preview_alt: "Screen preview from %s",
      announce_permission: "New permission request", announce_question: "New question", announce_offline: "Connection lost", announce_online: "Connected again",
      st_credential: "Password needed", waiting_credential: "Your answer is needed · Password", announce_credential: "Atlas needs a password",
      cred_title: "Sign in to %s", cred_lead: "Atlas reached the password step. Type the password here; it goes only to the sign-in below.",
      cred_service: "Service", cred_origin: "Site (exact address)", cred_account: "Account", cred_password: "Password",
      cred_show: "Show password", cred_hide: "Hide password", cred_use: "Use for this sign-in", cred_cancel: "Cancel",
      cred_persist: "Also save it in this computer's protected vault for this site and account",
      cred_note: "Used once for this sign-in, then deleted from memory. It is not added to the chat, not shown to the AI model and not stored on this phone. Unused, it is deleted after 5 minutes.",
      cred_expires: "Closes in %s", cred_expired: "This card expired. Atlas asks again if it still needs the password.", cred_sent: "Password delivered for this sign-in",
      cred_cancelled: "Credential request canceled", cred_empty: "Type the password first.", cred_verify_note: "Atlas checks the result on the page; a filled password is not yet a successful sign-in.",
      ctl_title: "Control is with you", ctl_reason: "Waiting for this step:", ctl_return: "Return control to Atlas",
      ctl_note: "Atlas will look at the screen again first; it won't assume the step is done.", ctl_returned: "Control returned. Atlas is checking the current screen.",
      ctl_canceled: "Control returned. The task was canceled, so it won't restart.", ctl_already: "Atlas already has control.",
      ctl_canceled_note: "This task was canceled; returning control will not restart it.",
      live_screen: "Live screen", tab_chat: "Chat", tab_screen: "Screen", view_switch: "Chat or live screen",
      zoom_in: "Zoom in", zoom_out: "Zoom out", zoom_fit: "Fit to width", fullscreen: "Full screen", exit_fullscreen: "Exit full screen", stop_watching: "Stop watching",
      scr_connecting: "Connecting…", scr_live: "Live", scr_stale: "Not updating", scr_stopped: "Stopped", scr_paused: "Paused in background", scr_error: "Unavailable",
      scr_fps: "%s fps", scr_age: "last frame %s s ago", scr_res: "%s×%s",
      scr_stale_text: "The picture is %s s old and may not match the screen.", scr_blank: "The captured picture is black. Streaming continues; this alone does not mean the computer is locked.",
      scr_capture_error: "The screen can't be captured right now: %s", scr_off: "Live screen is off for this phone. Enable it on the computer in /mobile.",
      scr_revoked: "This phone no longer has access.", scr_busy: "Too many phones are watching. Try again shortly.",
      scr_retry_wait: "Reconnecting in %s s…", scr_gave_up: "Couldn't reconnect.", scr_only_view: "View only: taps here don't control the computer.",
      scr_quality: "Quality changed: %s", scr_measured: "Capture %s fps · sent %s fps · %s KB/s",
      transfer_intro: "This Home Screen app has its own storage, so it needs to be connected once.",
      transfer_step1: "Open Atlas Remote in Safari (where this phone is already connected), go to Settings › Home Screen, and tap “Connect the Home Screen app”.",
      transfer_step2: "Type the eight-character code shown there.", transfer_code: "Connection code", transfer_button: "Connect",
      transfer_qr_hint: "Not connected anywhere yet? Scan a QR code from /mobile on your computer instead.",
      transfer_invalid: "The code is wrong, expired or already used. Create a new one in Safari.",
      transfer_offer: "On iPhone the Home Screen app does not share this browser's connection. After adding it, connect it with a one-time code.",
      transfer_create: "Connect the Home Screen app", transfer_code_note: "Type this code in the Home Screen app within 3 minutes. It works once.",
      install_now: "Install Atlas", install_inapp: "This page is open inside another app. Open it in Safari to add it to the Home Screen.",
      install_android_none: "If Install isn't offered, use Chrome's ⋮ menu › Add to Home screen.", install_done: "Atlas was installed.",
      update_ready: "A new version is ready.", update_reload: "Reload",
      resume_sent: "Returning control…",
    },
    tr: {
      help: "Eşleştirme nasıl çalışır", back: "Geri", more: "Diğer", settings: "Ayarlar", search: "Sohbetlerde ara", chats: "Sohbetler",
      pair_title: "Bilgisayarına bağlan", pair_help: "Bilgisayarındaki Atlas, /mobile ile bir QR kodu gösterir. Kodu taradığında bu sayfa tek kullanımlık bir bağlantıyla açılır. Bilgisayarın aynı altı haneli kodu gösterir; yalnızca iki kod aynıysa onayla.",
      pair_need_qr: "Bilgisayarındaki Atlas'ta eşleştirme QR kodunu aç ve bu telefonla tara.",
      pair_step_open: "Bilgisayarındaki Atlas'ta /mobile yaz.", pair_step_scan: "QR kodunu bu telefonun kamerasıyla tara.", pair_step_compare: "İki ekrandaki altı haneli kodu karşılaştır ve bilgisayarda onayla.",
      pair_invalid_title: "Bu QR kodu kullanılamıyor", pair_invalid: "Kod geçersiz, süresi dolmuş veya daha önce kullanılmış. Bilgisayarda yeni bir QR kodu göster ve tekrar tara.",
      pair_intro: "Bu telefona bir ad ver. Bilgisayarın bu adı karşılaştırma koduyla birlikte gösterecek.", device_name: "Telefon adı", pair_name_hint: "İstek gönderildikten sonra telefon adı değiştirilemez.",
      pair_button: "Bağlantı isteği gönder", pair_compare: "Aynı kodun bilgisayarında göründüğünü kontrol et.", your_computer: "Bilgisayarın",
      pair_waiting: "Bilgisayardaki onay bekleniyor.", pair_waiting_left: "Bilgisayardaki onay bekleniyor · %s kaldı",
      pair_after: "Onay verdiğinde sohbetlerine buradan devam edebilirsin.", cancel: "Vazgeç",
      pair_rejected_title: "Eşleştirme reddedildi", pair_rejected: "İstek bilgisayarda reddedildi. Tekrar denemek için orada yeni bir QR kodu göster.",
      pair_expired_title: "İsteğin süresi doldu", pair_expired: "Bilgisayardan zamanında yanıt gelmedi. Bilgisayarda yeni bir QR kodu göster ve tekrar tara.",
      pair_cancelled_title: "İstek geri çekildi", pair_cancelled: "Bu istek artık bilgisayarda onaya sunulmuyor. Yeniden eşleştirmek için orada yeni bir QR kodu göster.",
      pair_cancel_unsure: "Bağlantı kurulamadığı için istek geri çekilemedi. Süresi dolana kadar bilgisayarda görünebilir; orada onaylama.",
      pair_again: "Yeni QR kodu tara", pair_network: "Atlas'a ulaşılamadı. Bağlantını kontrol edip tekrar dene.",
      unpaired_title: "Bu telefonun eşleştirmesi kaldırıldı", unpaired: "Bilgisayarındaki yeni bir QR koduyla yeniden eşleştirebilirsin.",
      expired_title: "Eşleştirme sona erdi", expired: "Bu telefonun erişiminin süresi doldu veya bilgisayardan kaldırıldı. Yeni bir QR koduyla yeniden eşleştir.",
      connected: "Bağlı", reconnecting: "Bağlanıyor…", offline: "Çevrimdışı",
      list_foot: "Bilgisayardaki sohbetlerine buradan devam et.", today: "Bugün", yesterday: "Dün",
      loading: "Sohbetler yükleniyor…", list_error: "Sohbetler yüklenemedi.", retry: "Yeniden dene", no_tasks: "Henüz sohbet yok. Bilgisayardaki Atlas'ta başlattığın sohbetler burada görünür.",
      no_results: "“%s” ile eşleşen sohbet yok.", steps_done: "%d/%d adım tamamlandı",
      st_running: "Çalışıyor", st_permission: "İzin bekliyor", st_question: "Soru bekliyor", st_paused: "Duraklatıldı", st_error: "Hata", st_done: "Tamamlandı", st_ready: "Hazır",
      filter_all: "Tümü", filter_running: "Çalışıyor", filter_waiting: "Bekleyen",
      copy: "Kopyala", copied: "Kopyalandı", close: "Kapat", scroll_bottom: "En alta in",
      voice_input: "Sesli komut", voice_listening: "Dinleniyor…", typing_working: "Atlas çalışıyor…",
      chip_continue: "Devam et", chip_tests: "Testleri çalıştır", chip_compact: "Özetle", chip_diff: "Değişiklikleri göster",
      switch_model: "Model değiştir", model_search: "Model ara…", model_empty: "Eşleşen model bulunamadı.",
      model_switched: "Model değiştirildi: %s", model_failed: "Model değiştirilemedi",
      effort_label: "Düşünme eforu", effort_auto: "Oto efor", effort_switched: "Efor ayarlandı: %s",
      slash_commands: "Slash komutları", slash_model: "Yapay zekâ modelini değiştir", slash_screen: "Canlı ekranı aç/kapat",
      slash_preview: "Tek ekran görüntüsü al", slash_pause: "Görevi duraklat", slash_resume: "Görevi devam ettir",
      slash_refresh: "Sohbeti yenile", slash_sessions: "Sohbet listesine dön", slash_settings: "Ayarları aç",
      slash_review: "Mevcut değişiklikleri incele", slash_test: "Testleri çalıştır ve hataları kontrol et",
      slash_fix: "Sorunu incele ve düzelt", slash_explain: "Bunun nasıl çalıştığını açıkla",
      slash_compact: "Sohbet bağlamını özetle",
      compacting: "Sıkıştırılıyor…", compacted: "Sohbet sıkıştırıldı", compact_failed: "Sıkıştırılamadı",
      pause: "Duraklat", resume: "Devam et", stop: "Durdur", preview: "Tek ekran görüntüsü", refresh: "Yenile", view: "Görüntüle",
      message: "Mesaj", attach: "Dosya ekle", send: "Gönder", remove_attachment: "Eki kaldır",
      prompt_placeholder: "Atlas'a yanıt yaz…", prompt_offline: "Bağlantı kurulunca yazabilirsin…",
      offline_note: "Çevrimdışıyken mesaj gönderilmez.", sent: "Gönderildi", queued: "Mevcut çalışmadan sonra sıraya alındı", sending: "Gönderiliyor…",
      uploading: "Yükleniyor…", upload_failed: "Yüklenemedi", new_messages: "Yeni mesajlar",
      you: "Sen", atlas: "Atlas", activity: "Etkinlik", working: "Çalışıyor", elapsed: "Son mesajından beri geçen süre",
      edited: "Düzenlendi", editing: "Düzenleniyor", read: "Okundu", reply_error: "Bu yanıt bir hatayla sonlandı.",
      run_error: "Çalışma başarısız", stop_confirm: "Bu görev şimdi durdurulsun mu? Çalışan adımlar iptal edilir.",
      waiting_permission: "Yanıtın bekleniyor · İzin isteği", waiting_question: "Yanıtın bekleniyor · Soru", waiting: "Yanıtın bekleniyor",
      perm_title_file: "Dosya değişikliğine izin ver", perm_title_command: "Komut çalıştırmaya izin ver", perm_title_web: "Web erişimine izin ver", perm_title_generic: "“%s” işlemine izin ver",
      target_file: "Değiştirilecek dosya", target_command: "Çalıştırılacak komut", target_dir: "Çalışma klasörü", target: "Hedef", tool_action: "Araç: %s",
      scope_note: "“Bu görev için izin ver” yalnızca bu sohbette, aynı araç ve hedef için geçerlidir.",
      show_changes: "Değişiklikleri göster", hide_changes: "Değişiklikleri gizle", changes_count: "+%d −%d",
      allow: "Bir kez izin ver", allow_session: "Bu görev için izin ver", deny: "Reddet", back_to_chat: "Sohbete dön",
      pending_foot: "Yanıtın doğrudan bilgisayarındaki göreve iletilir.", answer_offline: "Bağlantı kurulunca yanıtlayabilirsin; Atlas isteğin hâlâ beklediğini doğrulayacak.",
      perm_allowed: "İzin verildi", perm_denied: "Reddedildi", stale: "Bu istek artık beklemiyor; başka yerde yanıtlanmış veya süresi dolmuş. Güncel durum gösteriliyor.",
      failed: "İstek başarısız", q_title: "Nasıl devam edelim?", q_multi_lead: "Atlas %d yanıt bekliyor.", your_answer: "Yanıtın",
      yes: "Evet", no: "Hayır", note_label: "Eklemek istediğin bir şey var mı?", note_placeholder: "İsteğe bağlı not…", free_placeholder: "Yanıtını yaz…",
      submit_answer: "Yanıtı gönder", cancel_question: "Soruyu iptal et", answer_sent: "Yanıt gönderildi", question_cancelled: "Soru iptal edildi",
      missing_answer: "Bu soruyu yanıtla.", missing_answers: "Bazı sorular hâlâ yanıt bekliyor.",
      lost_title: "Bağlantı kesildi", lost_text: "Son görüntü ve mesajlar güncel olmayabilir.",
      lost_network: "Bu telefon çevrimdışı.", lost_computer: "Bilgisayarındaki Atlas'a ulaşılamıyor. Bilgisayar uykuda olabilir veya Atlas kapatılmış olabilir.",
      unverified: "Durum doğrulanamıyor", last_update: "Son güncelleme %s", keep_open: "Atlas'ı bilgisayarında açık tut.", retry_stopped: "Otomatik yeniden deneme durdu.",
      paused_card: "Görev duraklatıldı", paused_text: "Devam ettirdiğinde Atlas kaldığı yerden sürer.",
      this_phone_group: "Bu telefon", paired_on: "Eşleştirildi · %s", appearance: "Görünüm", theme: "Tema", theme_light: "Açık", theme_dark: "Koyu", theme_system: "Sistem",
      notifications_group: "Bildirimler", notifications: "Soru ve izin istekleri",
      notify_note: "Atlas açıkken uygulama içinde bildirilir. İzin varsa tarayıcı bildirimi de gösterilir. Arka plan (push) bildirimi yoktur.",
      notify_unsupported: "Bu tarayıcı burada Atlas bildirimi gösteremiyor. Soruları ve izin isteklerini görmek için Atlas'ı aç.",
      notify_denied: "Tarayıcı bu sayfa için bildirimleri engelledi. Tarayıcı ayarlarından izin verebilirsin.",
      previews: "Ekran izleme", previews_on: "Bu telefonda açık", previews_off: "Bu telefonda kapalı", previews_unavailable: "Bu bilgisayarda kullanılamıyor",
      previews_off_note: "Bilgisayarda /mobile aç, telefonunu seç ve P tuşuyla ekran izlemeyi aç.", previews_on_note: "Sohbetteki ekran düğmesiyle Canlı ekranı aç.",
      connection: "Bağlantı", certificate: "Sertifika bilgisi", certificate_note: "Bu bilgisayarın sertifikasının SHA-256 parmak izi. Bilgisayarındaki /mobile ekranında görünenle aynı olmalı.",
      tailscale_note: "Tailscale Funnel üzerinden, tarayıcının zaten güvendiği bir sertifikayla bağlısın. Bilgisayarı açık ve uyanık tut; Funnel'ın bant genişliği sınırlıdır.",
      install_group: "Ana ekrana ekle", install_row: "Ana ekrana ekle",
      ios_step1: "Bu sayfayı Safari'de aç.", ios_step2: "Paylaş'a, ardından Ana Ekrana Ekle'ye dokun.", ios_step3: "Görünüyorsa Web Uygulaması Olarak Aç seçeneğini açık bırak ve Ekle'ye dokun.",
      android_step1: "Bu sayfayı Chrome'da aç.", android_step2: "⋮ menüsüne, ardından Ana ekrana ekle veya Uygulamayı yükle'ye dokun.", android_step3: "Yükle veya Ekle ile onayla.",
      install_note: "Atlas'ı yeni simgesinden aç. Yeniden eşleştirme istenirse bilgisayarda /mobile ile yeni bir QR kodu tara.",
      install_ios_summary: "Safari'de Paylaş'a, ardından Ana Ekrana Ekle'ye dokun.", install_android_summary: "Chrome'da ⋮ menüsüne, ardından Ana ekrana ekle'ye dokun.", installed: "Atlas ana ekrandan açıldı.",
      sign_out: "Bu telefonun eşleştirmesini kaldır", sign_out_confirm: "Bu telefon bu bilgisayara erişemez. Diğer eşleşmiş telefonlar etkilenmez. Yeniden eşleştirmek için yeni bir QR kodu gerekir.",
      sign_out_yes: "Eşleştirmeyi kaldır", version: "Atlas Remote %s", preview_alt: "%s ekran önizlemesi",
      announce_permission: "Yeni izin isteği", announce_question: "Yeni soru", announce_offline: "Bağlantı kesildi", announce_online: "Yeniden bağlandı",
      st_credential: "Şifre bekliyor", waiting_credential: "Yanıtın bekleniyor · Şifre", announce_credential: "Atlas bir şifre bekliyor",
      cred_title: "%s girişi", cred_lead: "Atlas şifre adımına geldi. Şifreyi buraya yaz; yalnızca aşağıdaki girişte kullanılır.",
      cred_service: "Hizmet", cred_origin: "Site (tam adres)", cred_account: "Hesap", cred_password: "Şifre",
      cred_show: "Şifreyi göster", cred_hide: "Şifreyi gizle", cred_use: "Bu giriş için kullan", cred_cancel: "İptal",
      cred_persist: "Bu site ve hesap için bu bilgisayarın korumalı kasasına da kaydet",
      cred_note: "Bu girişte bir kez kullanılır, sonra bellekten silinir. Sohbete eklenmez, yapay zekâ modeline gösterilmez ve bu telefonda saklanmaz. Kullanılmazsa 5 dakika sonra silinir.",
      cred_expires: "%s sonra kapanır", cred_expired: "Bu kartın süresi doldu. Şifre hâlâ gerekiyorsa Atlas yeniden sorar.", cred_sent: "Şifre bu giriş için iletildi",
      cred_cancelled: "Şifre isteği iptal edildi", cred_empty: "Önce şifreyi yaz.", cred_verify_note: "Atlas sonucu sayfada kontrol eder; şifrenin doldurulması girişin başarılı olduğu anlamına gelmez.",
      ctl_title: "Kontrol sende", ctl_reason: "Beklenen adım:", ctl_return: "Kontrolü Atlas'a geri ver",
      ctl_note: "Atlas önce ekrana yeniden bakar; adımın tamamlandığını varsaymaz.", ctl_returned: "Kontrol geri verildi. Atlas güncel ekranı kontrol ediyor.",
      ctl_canceled: "Kontrol geri verildi. Görev iptal edildiği için yeniden başlamaz.", ctl_already: "Kontrol zaten Atlas'ta.",
      ctl_canceled_note: "Bu görev iptal edildi; kontrolü geri vermek görevi yeniden başlatmaz.",
      live_screen: "Canlı ekran", tab_chat: "Sohbet", tab_screen: "Ekran", view_switch: "Sohbet veya canlı ekran",
      zoom_in: "Yakınlaştır", zoom_out: "Uzaklaştır", zoom_fit: "Genişliğe sığdır", fullscreen: "Tam ekran", exit_fullscreen: "Tam ekrandan çık", stop_watching: "İzlemeyi durdur",
      scr_connecting: "Bağlanıyor…", scr_live: "Canlı", scr_stale: "Güncellenmiyor", scr_stopped: "Durduruldu", scr_paused: "Arka planda duraklatıldı", scr_error: "Kullanılamıyor",
      scr_fps: "%s fps", scr_age: "son kare %s sn önce", scr_res: "%s×%s",
      scr_stale_text: "Görüntü %s sn eski; ekranla uyuşmayabilir.", scr_blank: "Yakalanan görüntü siyah. Yayın sürüyor; bu tek başına bilgisayarın kilitli olduğunu göstermez.",
      scr_capture_error: "Ekran şu anda yakalanamıyor: %s", scr_off: "Canlı ekran bu telefon için kapalı. Bilgisayarda /mobile ekranından aç.",
      scr_revoked: "Bu telefonun erişimi kalmadı.", scr_busy: "Çok fazla telefon izliyor. Biraz sonra tekrar dene.",
      scr_retry_wait: "%s sn içinde yeniden bağlanılıyor…", scr_gave_up: "Yeniden bağlanılamadı.", scr_only_view: "Yalnızca izleme: buradaki dokunuşlar bilgisayarı kontrol etmez.",
      scr_quality: "Kalite değişti: %s", scr_measured: "Yakalama %s fps · gönderim %s fps · %s KB/sn",
      transfer_intro: "Bu ana ekran uygulamasının kendi depolaması var; bir kez bağlanması gerekir.",
      transfer_step1: "Atlas Remote'u bu telefonun zaten bağlı olduğu Safari'de aç, Ayarlar › Ana ekrana ekle bölümünde “Ana ekran uygulamasını bağla”ya dokun.",
      transfer_step2: "Orada görünen sekiz karakterli kodu yaz.", transfer_code: "Bağlantı kodu", transfer_button: "Bağlan",
      transfer_qr_hint: "Henüz hiçbir yerde bağlı değil misin? Bilgisayardaki /mobile ekranından QR kodu tara.",
      transfer_invalid: "Kod yanlış, süresi dolmuş veya kullanılmış. Safari'de yeni bir kod oluştur.",
      transfer_offer: "iPhone'da ana ekran uygulaması bu tarayıcının bağlantısını paylaşmaz. Ekledikten sonra tek kullanımlık bir kodla bağla.",
      transfer_create: "Ana ekran uygulamasını bağla", transfer_code_note: "Bu kodu 3 dakika içinde ana ekran uygulamasına yaz. Bir kez çalışır.",
      install_now: "Atlas'ı yükle", install_inapp: "Bu sayfa başka bir uygulamanın içinde açık. Ana ekrana eklemek için Safari'de aç.",
      install_android_none: "Yükle seçeneği görünmüyorsa Chrome'un ⋮ menüsünden Ana ekrana ekle'yi kullan.", install_done: "Atlas yüklendi.",
      update_ready: "Yeni sürüm hazır.", update_reload: "Yenile",
      resume_sent: "Kontrol geri veriliyor…",
    },
  };
  let lang = (navigator.language || "en").toLowerCase().startsWith("tr") ? "tr" : "en";
  const t = (k, ...args) => {
    let s = (T[lang] && T[lang][k]) || T.en[k] || k;
    for (const a of args) s = s.replace(/%[sd]/, String(a));
    return s;
  };
  const $ = (id) => document.getElementById(id);
  const MAX_RETRIES = 6;
  const state = {
    me: null, csrf: "", seq: 0, sessions: new Map(), current: null, detail: null, es: null,
    conn: "offline", offlineReason: "", lastSync: 0, retries: 0, retryStopped: false,
    listStatus: "loading", query: "", filter: "all", errors: new Map(), upload: null, sending: false,
    qDrafts: new Map(), seenPending: new Set(), pendingOpen: false, paneKey: "", answering: false,
    activityOpen: new Map(), drafts: new Map(), unseen: false, pair: null,
    credBusy: new Set(), view: "chat", installPrompt: null,
    models: { provider: "", model: "", name: "", effort: "", defaultEffort: "", effortLevels: [], list: [] }, slashIdx: 0,
  };
  const appleMobile = /iPhone|iPad|iPod/.test(navigator.userAgent) || (navigator.platform === "MacIntel" && navigator.maxTouchPoints > 1);
  const android = /Android/i.test(navigator.userAgent);
  const standalone = () => navigator.standalone === true || window.matchMedia("(display-mode: standalone)").matches;
  const reduceMotion = window.matchMedia("(prefers-reduced-motion: reduce)");
  // Apps that embed a web view usually cannot add to the Home Screen.
  const inAppBrowser = appleMobile && (/FBAN|FBAV|Instagram|Line\/|GSA\/|Twitter|LinkedInApp|Snapchat|MicroMessenger|; wv\)/.test(navigator.userAgent) || !/Safari\//.test(navigator.userAgent) && !navigator.standalone);
  // The one-time pairing nonce is read once and removed from the address at
  // once, so a bookmark or Home Screen icon never captures an expired link.
  let pairNonce = new URLSearchParams(location.hash.slice(1)).get("pair");
  if (location.hash) history.replaceState(history.state, "", location.pathname);
  let refreshing = null;
  let resumeTimer = null;
  let staleTimer = null;
  let reloadTimer = null;
  let tickTimer = null;
  let toastTimer = null;
  // Reconnect delays grow from 1 s to 30 s with jitter, so a phone does not
  // hammer a relay whose computer is asleep. After MAX_RETRIES attempts the
  // phone stops and offers a manual retry; any success resets the count.
  let retryDelay = 1000;

  const store = {
    get(k) { try { return localStorage.getItem(k); } catch (_) { return null; } },
    set(k, v) { try { if (v === null || v === "") localStorage.removeItem(k); else localStorage.setItem(k, v); } catch (_) {} },
  };

  // ---------- DOM helpers ----------
  function el(tag, cls, text) {
    const e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text !== undefined && text !== null) e.textContent = text;
    return e;
  }
  function icon(name, cls) {
    const s = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    s.setAttribute("aria-hidden", "true");
    if (cls) s.setAttribute("class", cls);
    const u = document.createElementNS("http://www.w3.org/2000/svg", "use");
    u.setAttribute("href", "#i-" + name);
    s.append(u);
    return s;
  }
  function button(cls, text, type) {
    const b = el("button", cls, text);
    b.type = type || "button";
    return b;
  }
  function toast(text, bad) {
    const n = $("toast");
    n.textContent = text;
    n.classList.toggle("bad", !!bad);
    n.classList.remove("hidden");
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => n.classList.add("hidden"), 3200);
  }
  function announce(text) {
    const a = $("announce");
    a.textContent = "";
    setTimeout(() => { a.textContent = text; }, 50);
  }

  function applyI18n() {
    document.documentElement.lang = lang;
    document.querySelectorAll("[data-i18n]").forEach((n) => { n.textContent = t(n.dataset.i18n); });
    document.querySelectorAll("[data-i18n-label]").forEach((n) => { n.setAttribute("aria-label", t(n.dataset.i18nLabel)); n.title = t(n.dataset.i18nLabel); });
    document.querySelectorAll("[data-i18n-placeholder]").forEach((n) => { n.placeholder = t(n.dataset.i18nPlaceholder); });
    updateComposer();
  }

  // ---------- Theme ----------
  const darkQuery = window.matchMedia("(prefers-color-scheme: dark)");
  function themePref() { const v = store.get("atlas.theme"); return v === "light" || v === "dark" ? v : "system"; }
  function applyTheme() {
    const pref = themePref();
    if (pref === "system") delete document.documentElement.dataset.theme;
    else document.documentElement.dataset.theme = pref;
    const dark = pref === "dark" || (pref === "system" && darkQuery.matches);
    $("theme-color").setAttribute("content", dark ? "#141519" : "#ffffff");
    document.querySelectorAll('input[name="theme"]').forEach((r) => { r.checked = r.value === pref; });
  }
  darkQuery.addEventListener("change", applyTheme);

  // ---------- Formatting ----------
  const locale = () => (lang === "tr" ? "tr-TR" : "en");
  function fmtClock(sec) {
    if (!sec) return "";
    return new Date(sec * 1000).toLocaleTimeString(locale(), { hour: "2-digit", minute: "2-digit" });
  }
  function dayKey(d) { return d.getFullYear() + "-" + d.getMonth() + "-" + d.getDate(); }
  // dayLabel groups by the phone's own calendar day and time zone.
  function dayLabel(sec) {
    const d = new Date(sec * 1000);
    const now = new Date();
    const y = new Date(now.getFullYear(), now.getMonth(), now.getDate() - 1);
    if (dayKey(d) === dayKey(now)) return t("today");
    if (dayKey(d) === dayKey(y)) return t("yesterday");
    const opts = { day: "numeric", month: "long" };
    if (d.getFullYear() !== now.getFullYear()) opts.year = "numeric";
    return d.toLocaleDateString(locale(), opts);
  }
  function fmtElapsed(sec) {
    sec = Math.max(0, Math.floor(sec));
    const h = Math.floor(sec / 3600), m = Math.floor((sec % 3600) / 60), s = sec % 60;
    const two = (n) => String(n).padStart(2, "0");
    return h ? h + ":" + two(m) + ":" + two(s) : two(m) + ":" + two(s);
  }
  function fmtSize(n) { return n < 1024 ? n + " B" : n < 1048576 ? Math.round(n / 1024) + " KB" : (n / 1048576).toFixed(1) + " MB"; }
  function fold(s) { return (s || "").normalize("NFC").toLocaleLowerCase(locale()); }
  function basename(p) { const parts = String(p).split(/[\\/]/); return parts[parts.length - 1] || p; }
  function computerName() { return (state.me && state.me.computer && state.me.computer.name) || t("your_computer"); }

  // ---------- Safe markdown: builds DOM nodes, never HTML strings ----------
  const INLINE = /(`[^`\n]+`)|(\*\*[^*\n]+\*\*)|(\[[^\]\n]+\]\((https?:\/\/[^\s)]+)\))|(https?:\/\/[^\s<>()]*[^\s<>().,;:!?'"])/g;
  function safeLink(href, label) {
    const a = el("a", "", label);
    try {
      const u = new URL(href);
      if (u.protocol !== "https:" && u.protocol !== "http:") return el("span", "", label);
      a.href = u.href;
    } catch (_) { return el("span", "", label); }
    a.target = "_blank";
    a.rel = "noopener noreferrer";
    return a;
  }
  function inline(text, parent) {
    let last = 0;
    for (const m of text.matchAll(INLINE)) {
      if (m.index > last) parent.append(document.createTextNode(text.slice(last, m.index)));
      if (m[1]) parent.append(el("code", "", m[1].slice(1, -1)));
      else if (m[2]) parent.append(el("strong", "", m[2].slice(2, -2)));
      else if (m[3]) parent.append(safeLink(m[4], m[3].slice(1, m[3].indexOf("]"))));
      else if (m[5]) parent.append(safeLink(m[5], m[5]));
      last = m.index + m[0].length;
    }
    if (last < text.length) parent.append(document.createTextNode(text.slice(last)));
  }
  function copyWithFeedback(btn, text) {
    haptic();
    const done = () => {
      btn.dataset.copied = "true";
      const lbl = btn.querySelector("span");
      if (lbl) lbl.textContent = t("copied");
      clearTimeout(btn._copyTimer);
      btn._copyTimer = setTimeout(() => {
        delete btn.dataset.copied;
        if (lbl) lbl.textContent = t("copy");
      }, 1600);
    };
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(text).then(done).catch(() => {});
    }
  }
  function openLightbox(url) {
    haptic();
    const lb = $("lightbox");
    $("lightbox-img").src = url;
    lb.classList.remove("hidden");
    $("lightbox-close").focus();
  }
  function closeLightbox() {
    const lb = $("lightbox");
    if (lb.classList.contains("hidden")) return;
    lb.classList.add("hidden");
    $("lightbox-img").removeAttribute("src");
  }
  function markdown(text) {
    const root = el("div", "md");
    const lines = String(text).replace(/\r\n?/g, "\n").split("\n");
    let para = [];
    let list = null;
    const flushPara = () => {
      if (!para.length) return;
      const p = el("p");
      inline(para.join("\n"), p);
      root.append(p);
      para = [];
    };
    const flushList = () => { list = null; };
    for (let i = 0; i < lines.length; i++) {
      const line = lines[i];
      const fence = line.match(/^\s*```(.*)$/);
      if (fence) {
        flushPara(); flushList();
        const lang = (fence[1] || "").trim().split(/\s+/)[0] || "code";
        const code = [];
        i++;
        while (i < lines.length && !/^\s*```\s*$/.test(lines[i])) code.push(lines[i++]);
        const codeText = code.join("\n");
        const wrap = el("div", "code-block");
        const head = el("div", "code-head");
        head.append(el("span", "code-lang", lang));
        const copyBtn = button("code-copy");
        copyBtn.append(icon("copy"), el("span", "", t("copy")));
        copyBtn.addEventListener("click", () => copyWithFeedback(copyBtn, codeText));
        head.append(copyBtn);
        const pre = el("pre");
        pre.tabIndex = 0;
        pre.append(el("code", "", codeText));
        wrap.append(head, pre);
        root.append(wrap);
        continue;
      }
      const heading = line.match(/^(#{1,6})\s+(.*)$/);
      if (heading) {
        flushPara(); flushList();
        const h = el(heading[1].length <= 2 ? "h3" : "h4");
        inline(heading[2], h);
        root.append(h);
        continue;
      }
      const item = line.match(/^\s*(?:([-*+])|(\d+)[.)])\s+(.*)$/);
      if (item) {
        flushPara();
        const tag = item[1] ? "ul" : "ol";
        if (!list || list.tagName.toLowerCase() !== tag) { list = el(tag); root.append(list); }
        const li = el("li");
        inline(item[3], li);
        list.append(li);
        continue;
      }
      if (!line.trim()) { flushPara(); flushList(); continue; }
      flushList();
      para.push(line);
    }
    flushPara();
    return root;
  }

  // ---------- Network ----------
  function uuid() {
    if (crypto.randomUUID) return crypto.randomUUID();
    const b = crypto.getRandomValues(new Uint8Array(16));
    return Array.from(b, (x) => x.toString(16).padStart(2, "0")).join("");
  }
  async function api(path, opts = {}) {
    const headers = Object.assign({}, opts.headers || {});
    if (opts.body && !(opts.body instanceof FormData)) headers["Content-Type"] = "application/json";
    if (opts.method && opts.method !== "GET") {
      headers["X-CSRF-Token"] = state.csrf;
      headers["Idempotency-Key"] = opts.key || uuid();
    }
    const resp = await fetch(path, { method: opts.method || "GET", headers, credentials: "same-origin", cache: "no-store", body: opts.body instanceof FormData ? opts.body : opts.body ? JSON.stringify(opts.body) : undefined });
    let data = null;
    try { data = await resp.json(); } catch (_) { data = null; }
    if (!resp.ok) {
      const err = new Error((data && data.error && data.error.message) || resp.statusText || String(resp.status));
      err.status = resp.status;
      err.code = data && data.error && data.error.code;
      throw err;
    }
    return data;
  }
  // Actions retry once on a network failure with the same idempotency key,
  // so a dropped connection never runs the effect twice.
  async function act(path, body) {
    const key = uuid();
    try {
      return await api(path, { method: "POST", body, key });
    } catch (e) {
      if (e.status) {
        if (e.status === 401) startPairing("expired");
        throw e;
      }
      return await api(path, { method: "POST", body, key });
    }
  }
  const isStale = (e) => e && (e.code === "stale_request" || e.code === "stale_revision" || e.code === "not_found");

  // ---------- Connection state ----------
  function setConn(kind, reason) {
    const prev = state.conn;
    state.conn = kind;
    if (kind === "offline") state.offlineReason = reason || (navigator.onLine ? state.offlineReason || "computer" : "network");
    clearTimeout(staleTimer);
    // A short reconnect is normal after the phone wakes; only a lasting
    // one is presented as a lost connection.
    if (kind === "reconnecting") staleTimer = setTimeout(() => { if (state.conn === "reconnecting") setConn("offline", navigator.onLine ? "computer" : "network"); }, 6000);
    if (kind === "connected") { state.lastSync = Date.now(); state.retryStopped = false; }
    if (prev !== kind && prev && (kind === "offline" || (kind === "connected" && prev === "offline"))) announce(t(kind === "offline" ? "announce_offline" : "announce_online"));
    renderConn();
  }
  function renderConn() {
    const kind = state.conn;
    const cls = { connected: "ok", reconnecting: "warn", offline: "bad" }[kind] || "";
    for (const id of ["list-conn", "set-conn"]) {
      const c = $(id);
      c.className = "conn " + cls;
      c.textContent = t(kind);
    }
    const tc = $("task-conn");
    tc.className = "conn " + cls;
    tc.replaceChildren(el("span", "", computerName() + " · " + t(kind)));
    $("host-name").textContent = computerName();
    if (!$("view-task").classList.contains("hidden") && state.detail) renderTaskChrome();
    if (!$("view-settings").classList.contains("hidden")) renderSettings();
  }
  function scheduleRetry(fn) {
    clearTimeout(resumeTimer);
    if (state.retries >= MAX_RETRIES) {
      state.retryStopped = true;
      if (state.detail) renderTaskChrome();
      return;
    }
    state.retries++;
    const delay = retryDelay + Math.floor(Math.random() * 500);
    retryDelay = Math.min(retryDelay * 2, 30000);
    resumeTimer = setTimeout(fn, delay);
  }
  function manualRetry() {
    state.retries = 0;
    state.retryStopped = false;
    retryDelay = 1000;
    clearTimeout(resumeTimer);
    if (state.me) resumeConnection(); else boot();
  }

  // ---------- Routing ----------
  function show(view) {
    ["pair", "list", "task", "settings"].forEach((v) => $("view-" + v).classList.toggle("hidden", v !== view));
    document.body.classList.toggle("chat-open", view === "task");
    closeMenu();
    if (view !== "task") stopTick();
    if (view === "settings") renderSettings();
    if (view === "list") renderList();
    window.scrollTo(0, 0);
    // Move focus to the new screen's heading so screen readers announce it.
    const h = $("view-" + view).querySelector("h1");
    if (h && document.activeElement && document.activeElement !== document.body) h.focus({ preventScroll: true });
  }
  function navigate(view, id) {
    history.pushState({ view, id: id || null }, "", "/");
    route({ view, id });
  }
  function route(st) {
    if (!state.me) return;
    if (st.view === "task" && st.id) {
      openTask(st.id);
    } else if (st.view === "settings") {
      leaveTask();
      show("settings");
    } else {
      leaveTask();
      show("list");
      loadList().catch(() => {});
    }
  }
  function goBack() {
    if (history.state && history.state.view && history.state.view !== "list") history.back();
    else { history.replaceState({ view: "list" }, "", "/"); route({ view: "list" }); }
  }
  window.addEventListener("popstate", (e) => route(e.state || { view: "list" }));

  // ---------- Conversation list ----------
  function statusOf(s) {
    if (s.pending_credentials > 0) return ["waiting", t("st_credential"), "ring"];
    if (s.pending_permissions > 0) return ["waiting", t("st_permission"), "ring"];
    if (s.pending_questions > 0) return ["waiting", t("st_question"), "ring"];
    if (s.paused) return ["paused", t("st_paused"), "pause"];
    if (s.busy) return ["running", t("st_running"), "ring"];
    if ((state.errors.get(s.id) || []).length) return ["error", t("st_error"), "alert"];
    // Only a finished step list is evidence of completion; idle is "ready".
    if (s.todos_total > 0 && s.todos_done === s.todos_total) return ["done", t("st_done"), "check"];
    return ["", t("st_ready"), ""];
  }
  const haptic = () => { try { if (!reduceMotion.matches && navigator.vibrate) navigator.vibrate(8); } catch {} };

  function renderList() {
    const box = $("task-list");
    const msg = $("list-state");
    const filtersEl = $("list-filters");
    box.replaceChildren();
    msg.replaceChildren();
    msg.classList.add("hidden");
    if (state.listStatus === "loading" && !state.sessions.size) {
      filtersEl.classList.add("hidden");
      for (let i = 0; i < 4; i++) box.append(el("div", "skeleton"));
      msg.classList.remove("hidden");
      msg.append(el("span", "sr-only", t("loading")));
      return;
    }
    if (state.listStatus === "error" && !state.sessions.size) {
      filtersEl.classList.add("hidden");
      msg.classList.remove("hidden");
      msg.append(el("p", "", t("list_error")));
      const b = button("btn secondary", t("retry"));
      b.addEventListener("click", () => { state.listStatus = "loading"; renderList(); loadList().catch(() => {}); });
      msg.append(b);
      return;
    }
    const all = Array.from(state.sessions.values());
    const runningCount = all.filter((s) => statusOf(s)[0] === "running").length;
    const waitingCount = all.filter((s) => statusOf(s)[0] === "waiting").length;
    if (runningCount > 0 || waitingCount > 0) {
      filtersEl.replaceChildren();
      const opts = [
        { id: "all", label: t("filter_all"), count: all.length },
        ...(runningCount > 0 ? [{ id: "running", label: t("filter_running"), count: runningCount }] : []),
        ...(waitingCount > 0 ? [{ id: "waiting", label: t("filter_waiting"), count: waitingCount }] : []),
      ];
      if (!opts.some((o) => o.id === state.filter)) state.filter = "all";
      for (const o of opts) {
        const pill = button("filter-pill");
        pill.setAttribute("role", "tab");
        pill.setAttribute("aria-selected", String(state.filter === o.id));
        pill.append(document.createTextNode(o.label), el("span", "filter-count", String(o.count)));
        pill.addEventListener("click", () => { haptic(); state.filter = o.id; renderList(); });
        filtersEl.append(pill);
      }
      filtersEl.classList.remove("hidden");
    } else {
      state.filter = "all";
      filtersEl.classList.add("hidden");
    }
    const q = fold(state.query.trim());
    const items = all
      .filter((s) => state.filter === "all" || statusOf(s)[0] === state.filter)
      .filter((s) => !q || fold(s.title).includes(q) || fold(s.goal).includes(q))
      .sort((a, b) => (b.updated_at || 0) - (a.updated_at || 0));
    if (!state.sessions.size) {
      msg.classList.remove("hidden");
      msg.append(el("p", "", t("no_tasks")));
      return;
    }
    if (!items.length) {
      msg.classList.remove("hidden");
      msg.append(el("p", "", t("no_results", state.query.trim())));
      return;
    }
    let group = null;
    let label = "";
    for (const s of items) {
      const l = dayLabel(s.updated_at || s.created_at || 0);
      if (l !== label) {
        label = l;
        const sec = el("section");
        sec.append(el("h2", "", l));
        group = el("ul");
        sec.append(group);
        box.append(sec);
      }
      group.append(taskRow(s));
    }
  }
  function taskRow(s) {
    const li = el("li");
    const b = button("task-row");
    b.dataset.id = s.id;
    const main = el("span", "task-main");
    main.append(el("span", "task-title", s.title || s.id));
    let sub = s.goal || "";
    if (!sub && s.todos_total) sub = t("steps_done", s.todos_done, s.todos_total);
    if (sub) main.append(el("span", "task-sub", sub));
    const [cls, text, ic] = statusOf(s);
    if (cls) b.dataset.status = cls;
    let pill;
    if (cls) {
      pill = el("span", "pill " + cls);
      if (ic) pill.append(icon(ic === "check" ? "check-circle" : ic));
      pill.append(document.createTextNode(text));
    } else {
      pill = el("span", "sr-only", text);
    }
    b.append(main, pill, el("span", "task-time", fmtClock(s.updated_at)), icon("chevron", "chev"));
    b.addEventListener("click", () => navigate("task", s.id));
    li.append(b);
    return li;
  }
  async function loadList() {
    try {
      const data = await api("/api/sessions");
      state.sessions = new Map((data.sessions || []).map((s) => [s.id, s]));
      state.seq = Math.max(state.seq, data.seq || 0);
      state.listStatus = "ready";
      state.lastSync = Date.now();
    } catch (e) {
      state.listStatus = "error";
      if (e.status === 401) startPairing("expired");
      throw e;
    } finally {
      if (!$("view-list").classList.contains("hidden")) renderList();
    }
  }

  // ---------- Conversation ----------
  function leaveTask() {
    if (screen.open) { screen.open = false; exitExpanded(); screenDisconnect("stopped"); }
    state.view = "chat";
    state.current = null;
    state.detail = null;
    state.paneKey = "";
    state.pendingOpen = false;
    stopTick();
    const img = $("preview-img");
    if (img.src) { URL.revokeObjectURL(img.src); img.removeAttribute("src"); }
    img.classList.add("hidden");
  }
  async function openTask(id) {
    if (state.current !== id) {
      leaveTask();
      state.current = id;
      state.upload = null;
      state.unseen = false;
      $("messages").replaceChildren();
      $("activity").replaceChildren();
      $("status-card").replaceChildren();
      $("run-errors").replaceChildren();
      $("pending-pane").replaceChildren();
      const s = state.sessions.get(id);
      $("task-h").textContent = (s && s.title) || "";
      $("prompt").value = state.drafts.get(id) || store.get("atlas.draft." + id) || "";
      $("composer-note").textContent = "";
    }
    show("task");
    renderAttachment();
    updateComposer();
    autoGrow();
    loadModels();
    try { await loadTask(id, true); } catch (e) {
      if (e.status === 404) { toast(t("stale"), true); goBack(); return; }
      if (!e.status) setConn("offline");
      renderTaskChrome();
    }
  }
  async function loadTask(id, initial) {
    const d = await api("/api/sessions/" + encodeURIComponent(id));
    if (state.current !== id) return;
    state.detail = d;
    state.seq = Math.max(state.seq, d.seq || 0);
    state.lastSync = Date.now();
    const s = state.sessions.get(id);
    const pp = (d.permissions || []).length, pq = (d.questions || []).length, pc = (d.credentials || []).length;
    state.sessions.set(id, Object.assign(s || {}, d.session, { pending_permissions: pp, pending_questions: pq, pending_credentials: pc, paused: !!(d.workflow && d.workflow.paused) }));
    for (const key of pendingKeys(d)) {
      if (!state.seenPending.has(key)) { state.seenPending.add(key); state.pendingOpen = true; }
    }
    renderMessages(initial);
    renderTaskChrome();
  }
  function scheduleReload() {
    clearTimeout(reloadTimer);
    reloadTimer = setTimeout(() => { if (state.current) loadTask(state.current).catch(() => {}); }, 150);
  }

  const scroller = () => $("scroll");
  function nearBottom() { const s = scroller(); return s.scrollHeight - s.scrollTop - s.clientHeight < 96; }
  function toBottom() { const s = scroller(); s.scrollTop = s.scrollHeight; state.unseen = false; $("new-msgs").classList.add("hidden"); }

  function renderMessages(forceBottom) {
    const d = state.detail;
    if (!d) return;
    const s = scroller();
    const stick = forceBottom || nearBottom();
    const keep = s.scrollTop;
    const before = $("messages").childElementCount;
    const ol = $("messages");
    ol.replaceChildren();
    let lastDay = "";
    let prevRole = "";
    for (const m of d.messages || []) {
      const hasText = m.text && m.text.trim();
      const hasImages = Array.isArray(m.images) && m.images.length > 0;
      if (m.role !== "user" && m.role !== "assistant" && !(m.role === "tool" && hasImages)) continue;
      if (m.role === "assistant" && !hasText && !hasImages && !m.error) continue;
      const when = m.created_at || 0;
      const day = when ? dayKey(new Date(when * 1000)) : lastDay;
      if (day !== lastDay && when) {
        ol.append(el("li", "day", dayLabel(when) + ", " + fmtClock(when)));
        lastDay = day;
        prevRole = "";
      }
      ol.append(messageNode(m, prevRole === m.role && m.role === "assistant"));
      prevRole = m.role;
    }
    renderActivity();
    renderRunErrors();
    if (stick) toBottom();
    else {
      s.scrollTop = keep;
      if (ol.childElementCount > before) { state.unseen = true; $("new-msgs").classList.remove("hidden"); }
    }
    updateScrollFab();
  }
  function updateScrollFab() {
    const s = $("scroll");
    const far = s.scrollHeight - s.scrollTop - s.clientHeight > 140;
    $("scroll-bottom").classList.toggle("hidden", !far);
    $("scroll-fab-dot").classList.toggle("hidden", !state.unseen);
  }
  function messageNode(m, cont) {
    const li = el("li", "msg " + (m.role === "tool" ? "assistant" : m.role) + (cont ? " cont" : ""));
    li.dataset.id = m.id;
    if (m.role === "user") {
      const b = el("div", "bubble");
      b.append(el("span", "sr-only", t("you") + ": "));
      b.append(markdown(m.text || ""));
      appendFiles(b, m);
      appendImages(b, m);
      li.append(b);
      return li;
    }
    const av = el("div", "avatar");
    av.append(icon("mark"));
    li.append(av);
    li.append(el("div", "who msg-body", t("atlas")));
    const body = el("div", "msg-body");
    if (m.text && m.text.trim()) body.append(markdown(m.text));
    appendImages(body, m);
    if (m.error) {
      const n = el("p", "msg-note bad");
      n.append(icon("alert"), document.createTextNode(t("reply_error")));
      body.append(n);
    }
    if (m.role === "assistant" && m.text && m.text.trim()) {
      const foot = el("div", "msg-foot");
      if (m.created_at) foot.append(el("span", "", fmtClock(m.created_at)));
      const copyBtn = button("msg-copy");
      copyBtn.append(icon("copy"), el("span", "", t("copy")));
      copyBtn.addEventListener("click", () => copyWithFeedback(copyBtn, m.text));
      foot.append(copyBtn);
      body.append(foot);
    }
    li.append(body);
    return li;
  }

  function appendFiles(body, m) {
    const list = Array.isArray(m.files) ? m.files : [];
    if (!list.length) return;
    const row = el("div", "msg-files");
    for (const f of list) {
      const chip = el("span", "msg-file");
      chip.textContent = (f.name || "attachment") + (typeof f.size === "number" && f.size > 0 ? " · " + fmtSize(f.size) : "");
      chip.title = f.mime_type || "";
      row.append(chip);
    }
    body.append(row);
  }

  function appendImages(body, m) {
    for (const media of m.images || []) {
      // Only authenticated gateway media is loaded, never model-supplied URLs.
      if (typeof media.url !== "string" || !/^\/api\/sessions\/[^/]+\/messages\/[^/]+\/images\/\d+$/.test(media.url)) continue;
      const link = el("a", "chat-image");
      link.href = media.url;
      link.target = "_blank";
      link.rel = "noopener";
      link.addEventListener("click", (e) => { e.preventDefault(); openLightbox(media.url); });
      const img = el("img");
      img.src = media.url;
      img.alt = t("view");
      img.loading = "lazy";
      img.addEventListener("load", () => { if (nearBottom()) toBottom(); });
      img.addEventListener("error", () => { img.remove(); link.textContent = t("failed"); });
      link.append(img);
      body.append(link);
    }
  }

  function currentRun(d) {
    const msgs = d.messages || [];
    let i = msgs.length - 1;
    while (i >= 0 && msgs[i].role !== "user") i--;
    return { lastUser: i >= 0 ? msgs[i] : null, after: msgs.slice(i + 1) };
  }
  function renderActivity() {
    const box = $("activity");
    const d = state.detail;
    box.replaceChildren();
    if (!d) return;
    const { lastUser, after } = currentRun(d);
    const files = new Map();
    for (const m of after) for (const tc of m.tool_calls || []) if (tc.path) files.set(tc.path, tc);
    const todos = d.todos || [];
    const busy = !!d.session.busy;
    if (!todos.length && !files.size && !busy) { stopTick(); return; }
    const sid = d.session.id;
    const open = state.activityOpen.has(sid) ? state.activityOpen.get(sid) : true;
    const card = el("div", "activity");
    const head = button("activity-head");
    head.setAttribute("aria-expanded", String(open));
    head.setAttribute("aria-controls", "activity-body");
    const live = busy && state.conn === "connected";
    head.append(icon(live ? "refresh" : todos.length && todos.every((x) => x.status === "completed") ? "check-circle" : "ring", "spin" + (live && !reduceMotion.matches ? " live" : "")));
    const active = todos.find((x) => x.status === "in_progress");
    const title = busy ? (active && (active.active_form || active.content)) || t("working") : t("activity");
    head.append(el("span", "activity-title", title));
    const time = el("span", "activity-time");
    time.id = "activity-time";
    // A running timer is a liveness claim; it is shown only while connected.
    if (live && lastUser && lastUser.created_at) {
      time.dataset.since = String(lastUser.created_at);
      time.title = t("elapsed");
      time.setAttribute("aria-label", t("elapsed"));
      time.textContent = fmtElapsed(Date.now() / 1000 - lastUser.created_at);
    } else if (todos.length) {
      time.textContent = todos.filter((x) => x.status === "completed").length + "/" + todos.length;
    }
    head.append(time, icon("down", "chev-up"));
    head.addEventListener("click", () => {
      const now = head.getAttribute("aria-expanded") !== "true";
      state.activityOpen.set(sid, now);
      head.setAttribute("aria-expanded", String(now));
      body.classList.toggle("collapsed", !now);
    });
    const body = el("div", "activity-body" + (open ? "" : " collapsed"));
    body.id = "activity-body";
    const inner = el("div", "activity-body-inner");
    if (todos.length) {
      const doneCount = todos.filter((x) => x.status === "completed").length;
      const prog = el("div", "activity-progress");
      const fill = el("div", "activity-progress-fill");
      fill.style.width = Math.round((doneCount / todos.length) * 100) + "%";
      prog.append(fill);
      card.append(head, prog);
      const ul = el("ul", "steps-list");
      for (const td of todos) {
        const done = td.status === "completed", act = td.status === "in_progress";
        const li = el("li", "step" + (done ? " done" : act ? " active" : ""));
        li.append(icon(done ? "check-circle" : "ring"));
        li.append(el("span", "", act ? td.active_form || td.content : td.content));
        ul.append(li);
      }
      inner.append(ul);
    } else {
      card.append(head);
    }
    if (files.size) {
      const ul = el("ul", "files");
      for (const [path, tc] of files) {
        const li = el("li", "file");
        li.append(icon("file"));
        const n = el("span", "fname", basename(path));
        n.title = path;
        li.append(n);
        const edit = /edit|write|patch/i.test(tc.name);
        li.append(el("span", "fstate", edit ? t(tc.finished ? "edited" : "editing") : /view|read/i.test(tc.name) ? t("read") : tc.name));
        ul.append(li);
      }
      inner.append(ul);
    }
    body.append(inner);
    card.append(body);
    if (todos.length || files.size) box.append(card);
    if (live && !todos.length && !files.size) {
      const trow = el("div", "typing-row");
      const av = el("div", "avatar live-ring");
      av.append(icon("mark"));
      const tb = el("div", "typing-bubble");
      const dots = el("span", "typing-dots");
      dots.append(el("span"), el("span"), el("span"));
      tb.append(dots, el("span", "", t("typing_working")));
      trow.append(av, tb);
      box.append(trow);
    }
    if (live && time.dataset.since) startTick(); else stopTick();
  }
  function startTick() {
    if (tickTimer) return;
    tickTimer = setInterval(() => {
      const n = $("activity-time");
      if (!n || !n.dataset.since || document.hidden || state.conn !== "connected") { stopTick(); return; }
      n.textContent = fmtElapsed(Date.now() / 1000 - Number(n.dataset.since));
    }, 1000);
  }
  function stopTick() { clearInterval(tickTimer); tickTimer = null; }

  function renderRunErrors() {
    const box = $("run-errors");
    box.replaceChildren();
    for (const message of state.errors.get(state.current) || []) {
      const n = el("div", "notice bad run-error");
      n.setAttribute("role", "alert");
      n.append(icon("alert"));
      const d = el("div");
      d.append(el("strong", "", t("run_error")), el("p", "", message));
      n.append(d);
      box.append(n);
    }
  }

  function renderTaskChrome() {
    const d = state.detail;
    const online = state.conn === "connected";
    const s = (d && d.session) || state.sessions.get(state.current) || {};
    $("task-h").textContent = s.title || "";
    // Connection loss is shown as such; it is not proof the task stopped.
    const lost = state.conn === "offline";
    const wasLost = !$("offline-banner").classList.contains("hidden");
    $("offline-banner").classList.toggle("hidden", !lost);
    $("offline-title").textContent = t("lost_title");
    $("offline-text").textContent = t("lost_text");
    const card = $("status-card");
    card.replaceChildren();
    if (lost) {
      const c = el("div", "status-card");
      const h = el("div", "status-head");
      h.append(icon("pause"));
      const tx = el("div");
      tx.append(el("strong", "", t("unverified")));
      if (state.lastSync) tx.append(el("span", "muted small", t("last_update", fmtClock(state.lastSync / 1000))));
      h.append(tx);
      c.append(h);
      c.append(el("p", "muted small", state.offlineReason === "network" ? t("lost_network") : t("lost_computer")));
      const b = button("btn primary block", t("retry"));
      b.id = "retry-btn";
      b.addEventListener("click", manualRetry);
      c.append(b);
      c.append(el("p", "foot", state.retryStopped ? t("retry_stopped") + " " + t("keep_open") : t("keep_open")));
      card.append(c);
    } else if (d && d.interaction && d.interaction.paused) {
      card.append(controlCard(d));
    } else if (d && d.workflow && d.workflow.available && d.workflow.paused) {
      const c = el("div", "status-card");
      const h = el("div", "status-head");
      h.append(icon("pause"));
      const tx = el("div");
      tx.append(el("strong", "", t("paused_card")), el("span", "muted small", t("paused_text")));
      h.append(tx);
      c.append(h);
      const b = button("btn secondary block", t("resume"));
      b.addEventListener("click", () => control("resume", b));
      c.append(b);
      card.append(c);
    }
    const perms = (d && d.permissions) || [], qs = (d && d.questions) || [], creds = (d && d.credentials) || [];
    const pending = perms.length + qs.length + creds.length;
    $("waiting-banner").classList.toggle("hidden", !pending || state.pendingOpen);
    $("waiting-text").textContent = creds.length ? t("waiting_credential") : perms.length ? t("waiting_permission") : qs.length ? t("waiting_question") : t("waiting");
    const wf = (d && d.workflow) || {};
    $("m-pause").classList.toggle("hidden", !wf.available || !!wf.paused);
    $("m-resume").classList.toggle("hidden", !wf.available || !wf.paused);
    $("m-preview").classList.toggle("hidden", !(state.me && state.me.preview_available && state.me.device.previews));
    $("m-screen").classList.toggle("hidden", !screenAllowed());
    $("screen-btn").classList.toggle("hidden", !screenAllowed());
    for (const id of ["m-pause", "m-resume", "m-preview", "m-screen"]) $(id).disabled = !online;
    $("stop-btn").classList.toggle("hidden", !(wf.available && s.busy && online));
    let model = (state.models && (state.models.name || state.models.model)) || "";
    if (!model) {
      for (const m of (d && d.messages) || []) if (m.model) model = m.model;
    }
    const hasModelPicker = !!(state.models && state.models.list && state.models.list.length);
    const modelLabel = model || (hasModelPicker ? t("switch_model") : "");
    $("model-label").textContent = modelLabel;
    $("model-name").title = modelLabel;
    $("model-name").disabled = !online;
    $("model-name").classList.toggle("hidden", !online || !modelLabel);
    renderPendingPane();
    updateComposer();
    if (d) renderActivity();
    if (lost && !wasLost) toBottom();
  }

  // ---------- Models & Slash Commands ----------
  async function loadModels() {
    try {
      const data = await api("/api/models");
      state.models = {
        provider: data.provider || "",
        model: data.model || "",
        name: data.name || data.model || "",
        effort: data.effort || "",
        defaultEffort: data.default_effort || "",
        effortLevels: Array.isArray(data.effort_levels) ? data.effort_levels : [],
        list: Array.isArray(data.models) ? data.models : [],
      };
      renderTaskChrome();
      if (!$("model-sheet").classList.contains("hidden")) renderModelList();
    } catch (_) {}
  }

  function renderEffortBar() {
    const bar = $("effort-bar");
    const levels = (state.models && state.models.effortLevels) || [];
    if (!levels.length || !state.models.provider || !state.models.model) {
      bar.classList.add("hidden");
      bar.replaceChildren();
      return;
    }
    bar.classList.remove("hidden");
    bar.replaceChildren();
    const head = el("div", "effort-head");
    head.append(el("span", "", t("effort_label")));
    bar.append(head);
    const pills = el("div", "effort-pills");
    pills.setAttribute("role", "radiogroup");
    pills.setAttribute("aria-label", t("effort_label"));
    const activeEffort = state.models.effort || state.models.defaultEffort || "";
    const choices = ["auto", ...levels];
    for (const lvl of choices) {
      const isActive = lvl === activeEffort;
      const b = el("button", "effort-pill" + (isActive ? " active" : ""), lvl === "auto" ? t("effort_auto") : lvl);
      b.type = "button";
      b.setAttribute("role", "radio");
      b.setAttribute("aria-checked", String(isActive));
      b.addEventListener("click", () => selectEffort(lvl));
      pills.append(b);
    }
    bar.append(pills);
  }

  async function selectEffort(effort) {
    if (!state.models.provider || !state.models.model) return;
    haptic();
    try {
      const data = await act("/api/model", { provider: state.models.provider, model: state.models.model, effort });
      state.models = {
        provider: data.provider || state.models.provider,
        model: data.model || state.models.model,
        name: data.name || state.models.name,
        effort: data.effort || "",
        defaultEffort: data.default_effort || "",
        effortLevels: Array.isArray(data.effort_levels) ? data.effort_levels : state.models.effortLevels,
        list: Array.isArray(data.models) ? data.models : state.models.list,
      };
      renderEffortBar();
      renderTaskChrome();
      toast(t("effort_switched", effort === "auto" ? t("effort_auto") : effort));
    } catch (e) {
      toast(t("model_failed") + ": " + e.message, true);
    }
  }

  function renderModelList() {
    renderEffortBar();
    const box = $("model-list");
    const q = ($("model-search").value || "").trim().toLowerCase();
    const items = (state.models.list || []).filter((m) => {
      if (!q) return true;
      return (m.name + " " + m.model + " " + m.provider_name + " " + m.provider).toLowerCase().includes(q);
    });
    box.replaceChildren();
    if (!items.length) {
      box.append(el("p", "muted small", t("model_empty")));
      return;
    }
    const groups = new Map();
    for (const m of items) {
      const key = m.provider_name || m.provider;
      if (!groups.has(key)) groups.set(key, []);
      groups.get(key).push(m);
    }
    for (const [providerName, list] of groups.entries()) {
      const grp = el("div", "model-group");
      grp.append(el("div", "model-group-title", providerName));
      for (const m of list) {
        const active = m.provider === state.models.provider && m.model === state.models.model;
        const btn = el("button", "model-opt" + (active ? " active" : ""));
        btn.type = "button";
        btn.setAttribute("role", "option");
        btn.setAttribute("aria-selected", String(active));
        const left = el("div");
        left.append(el("div", "", m.name || m.model));
        if (m.name && m.name !== m.model) left.append(el("div", "model-opt-id", m.model));
        btn.append(left);
        if (active) btn.append(el("span", "model-opt-check", "✓"));
        btn.addEventListener("click", () => selectModel(m.provider, m.model));
        grp.append(btn);
      }
      box.append(grp);
    }
  }

  function openModelSheet() {
    haptic();
    $("model-search").value = "";
    $("model-sheet").classList.remove("hidden");
    renderModelList();
    loadModels();
    setTimeout(() => $("model-search").focus(), 40);
  }

  function closeModelSheet() {
    $("model-sheet").classList.add("hidden");
  }

  async function selectModel(provider, model) {
    haptic();
    try {
      const data = await act("/api/model", { provider, model });
      state.models = {
        provider: data.provider || provider,
        model: data.model || model,
        name: data.name || model,
        effort: data.effort || "",
        defaultEffort: data.default_effort || "",
        effortLevels: Array.isArray(data.effort_levels) ? data.effort_levels : [],
        list: Array.isArray(data.models) ? data.models : state.models.list,
      };
      closeModelSheet();
      renderTaskChrome();
      toast(t("model_switched", state.models.name || model));
    } catch (e) {
      toast(t("model_failed") + ": " + e.message, true);
    }
  }

  const SLASH_COMMANDS = [
    { cmd: "/model", descKey: "slash_model", run: () => openModelSheet() },
    { cmd: "/screen", descKey: "slash_screen", run: () => { if (screen.open && state.view === "screen") closeScreen(); else openScreen(); } },
    { cmd: "/preview", descKey: "slash_preview", run: () => $("m-preview").click() },
    { cmd: "/pause", descKey: "slash_pause", run: () => control("pause", $("m-pause")) },
    { cmd: "/resume", descKey: "slash_resume", run: () => control("resume", $("m-resume")) },
    { cmd: "/refresh", descKey: "slash_refresh", run: () => manualRetry() },
    { cmd: "/compact", descKey: "slash_compact", run: () => compactSession() },
    { cmd: "/review", descKey: "slash_review", promptKey: "slash_review" },
    { cmd: "/test", descKey: "slash_test", promptKey: "slash_test" },
    { cmd: "/fix", descKey: "slash_fix", promptKey: "slash_fix" },
    { cmd: "/explain", descKey: "slash_explain", promptKey: "slash_explain" },
    { cmd: "/sessions", descKey: "slash_sessions", run: () => goBack() },
    { cmd: "/settings", descKey: "slash_settings", run: () => openSettings() },
  ];

  function filteredSlashCommands() {
    const val = $("prompt").value;
    if (!val.startsWith("/") || val.includes("\n") || val.includes(" ")) return [];
    const q = val.toLowerCase();
    return SLASH_COMMANDS.filter((c) => c.cmd.startsWith(q));
  }

  function closeSlashMenu() {
    $("slash-menu").classList.add("hidden");
  }

  function executeSlashCommand(item) {
    haptic();
    const ta = $("prompt");
    closeSlashMenu();
    if (item.run) {
      ta.value = "";
      autoGrow();
      saveDraft();
      updateComposer();
      item.run();
      return;
    }
    ta.value = item.prompt || t(item.promptKey);
    autoGrow();
    saveDraft();
    updateComposer();
    ta.focus();
  }

  function renderSlashMenu() {
    const items = filteredSlashCommands();
    const menu = $("slash-menu");
    if (!items.length || state.conn !== "connected") {
      closeSlashMenu();
      return;
    }
    if (state.slashIdx >= items.length) state.slashIdx = 0;
    menu.replaceChildren();
    items.forEach((item, idx) => {
      const b = el("button", "slash-item" + (idx === state.slashIdx ? " active" : ""));
      b.type = "button";
      b.setAttribute("role", "option");
      b.setAttribute("aria-selected", String(idx === state.slashIdx));
      b.append(el("span", "slash-cmd", item.cmd), el("span", "slash-desc", t(item.descKey)));
      b.addEventListener("click", () => executeSlashCommand(item));
      menu.append(b);
    });
    menu.classList.remove("hidden");
  }

  // ---------- Composer ----------
  function updateComposer() {
    const online = state.conn === "connected";
    const ta = $("prompt");
    ta.placeholder = online ? t("prompt_placeholder") : t("prompt_offline");
    const uploading = state.upload && state.upload.state === "uploading";
    const ready = state.upload && state.upload.state === "ready";
    $("send").disabled = !online || state.sending || !!uploading || (!ta.value.trim() && !ready) || !state.current;
    $("attach").disabled = !online || !state.current;
    $("attach-label").classList.toggle("disabled", !online);
    $("mic-btn").disabled = !online || !state.current;
    if (!online) $("composer-note").textContent = t("offline_note");
    else if ($("composer-note").textContent === t("offline_note")) $("composer-note").textContent = "";
  }
  function autoGrow() {
    const ta = $("prompt");
    ta.style.height = "auto";
    ta.style.height = Math.min(ta.scrollHeight, 160) + "px";
  }
  function saveDraft() {
    if (!state.current) return;
    const v = $("prompt").value;
    state.drafts.set(state.current, v);
    store.set("atlas.draft." + state.current, v);
  }
  function renderAttachment() {
    const u = state.upload;
    $("attach-chip").classList.toggle("hidden", !u);
    const thumb = $("attach-thumb");
    const ico = $("attach-icon");
    if (!u) {
      thumb.classList.add("hidden");
      thumb.removeAttribute("src");
      ico.classList.remove("hidden");
      return;
    }
    if (u.previewUrl) {
      thumb.src = u.previewUrl;
      thumb.classList.remove("hidden");
      ico.classList.add("hidden");
    } else {
      thumb.classList.add("hidden");
      ico.classList.remove("hidden");
    }
    $("attach-name").textContent = u.name;
    const st = $("attach-state");
    st.className = "attach-state" + (u.state === "failed" ? " bad" : "");
    st.textContent = u.state === "uploading" ? t("uploading") : u.state === "failed" ? t("upload_failed") + (u.error ? ": " + u.error : "") : fmtSize(u.size);
  }
  async function compactSession() {
    if (!state.current || state.conn !== "connected" || state.sending) return;
    haptic();
    const id = state.current;
    state.sending = true;
    $("composer-note").textContent = t("compacting");
    updateComposer();
    try {
      await act("/api/sessions/" + encodeURIComponent(id) + "/compact", {});
      if (state.current === id) {
        $("composer-note").textContent = "";
        toast(t("compacted"));
        await loadTask(id, false);
      }
    } catch (e) {
      if (state.current === id) $("composer-note").textContent = "";
      toast(t("compact_failed") + ": " + e.message, true);
    } finally {
      state.sending = false;
      updateComposer();
    }
  }
  async function sendPrompt() {
    const text = $("prompt").value.trim();
    const ids = state.upload && state.upload.state === "ready" && state.upload.id ? [state.upload.id] : [];
    if ((!text && !ids.length) || !state.current || state.sending || state.conn !== "connected") return;
    if (text.toLowerCase() === "/compact") {
      $("prompt").value = "";
      autoGrow();
      saveDraft();
      updateComposer();
      compactSession();
      return;
    }
    haptic();
    const id = state.current;
    state.sending = true;
    $("composer-note").textContent = t("sending");
    updateComposer();
    try {
      const data = await act("/api/sessions/" + encodeURIComponent(id) + "/prompt", { text, attachment_ids: ids });
      if (state.current === id) {
        $("prompt").value = "";
        autoGrow();
        state.upload = null;
        renderAttachment();
        if (data && data.action === "compact") {
          $("composer-note").textContent = "";
          toast(t("compacted"));
          loadTask(id, false).catch(() => {});
        } else {
          $("composer-note").textContent = data && data.action === "interaction_resume" ? (data.canceled ? t("ctl_canceled") : t("ctl_returned")) : data && data.queued ? t("queued") : t("sent");
          const noteText = $("composer-note").textContent;
          if (noteText === t("sent")) setTimeout(() => { if ($("composer-note").textContent === t("sent")) $("composer-note").textContent = ""; }, 1800);
        }
      }
      state.drafts.delete(id);
      store.set("atlas.draft." + id, null);
      state.errors.delete(id);
      renderRunErrors();
      toBottom();
    } catch (e) {
      $("composer-note").textContent = e.code === "not_paused" ? t("ctl_already") : t("failed") + ": " + e.message;
      if (!e.status) setConn("offline");
    } finally {
      state.sending = false;
      updateComposer();
      if (text === "/resume-use" && state.current === id) loadTask(id).catch(() => {});
    }
  }
  async function control(action, b) {
    const d = state.detail;
    if (!d || !d.workflow || !d.workflow.available) return;
    if (action === "stop" && !confirm(t("stop_confirm"))) return;
    haptic();
    if (b) b.disabled = true;
    try {
      await act("/api/sessions/" + encodeURIComponent(state.current) + "/control", { action, revision: d.workflow.revision });
    } catch (e) {
      toast(isStale(e) ? t("stale") : t("failed") + ": " + e.message, !isStale(e));
    } finally {
      if (b) b.disabled = false;
      if (state.current) await loadTask(state.current).catch(() => {});
    }
  }

  // ---------- Permission and question pane ----------
  function questionKey(q) { return JSON.stringify({ id: q.id, session: q.session_id, questions: q.questions }); }
  function pendingKeys(d) {
    return [...(d.credentials || []).map((c) => "c:" + c.id), ...(d.permissions || []).map((p) => "p:" + p.id + ":" + p.tool_call_id), ...(d.questions || []).map((q) => "q:" + questionKey(q))];
  }
  function renderPendingPane() {
    const d = state.detail;
    const pane = $("pending-pane");
    const perms = (d && d.permissions) || [], qs = (d && d.questions) || [], creds = (d && d.credentials) || [];
    const open = state.pendingOpen && perms.length + qs.length + creds.length > 0;
    pane.classList.toggle("hidden", !open);
    applyView(open);
    if (open) $("new-msgs").classList.add("hidden");
    if (!open) {
      // Closing the pane drops any typed secret with its DOM node.
      state.paneKey = "";
      pane.replaceChildren();
      return;
    }
    // Rebuild only when the pending set or the connection changes, so an
    // unrelated event never steals focus from a half-written answer.
    // A credential card keeps its typed value across connection blips; its
    // button follows the connection instead of rebuilding the form.
    const key = pendingKeys(d).join("|") + (creds.length ? "" : "#" + state.conn);
    if (key === state.paneKey) { syncCredentialForm(); return; }
    const hadFocus = pane.contains(document.activeElement);
    state.paneKey = key;
    pane.replaceChildren();
    const total = perms.length + qs.length + creds.length;
    const chip = el("div", "wait-chip");
    chip.setAttribute("role", "status");
    chip.append(el("span", "dot warn"), el("span", "", t("waiting")));
    if (total > 1) chip.append(el("span", "count", "1/" + total));
    pane.append(chip);
    if (creds.length) pane.append(credentialView(creds[0]));
    else if (perms.length) pane.append(permissionView(perms[0]));
    else pane.append(questionView(qs[0]));
    const back = el("div", "back-to-chat");
    const bb = button("link-btn");
    bb.append(icon("arrow-left"), document.createTextNode(t("back_to_chat")));
    bb.addEventListener("click", () => { state.pendingOpen = false; renderTaskChrome(); toBottom(); $("prompt").focus({ preventScroll: true }); });
    back.append(bb);
    pane.append(back);
    if (!hadFocus) pane.scrollTop = 0;
  }
  function permissionKind(p) {
    const tool = (p.tool || "").toLowerCase();
    if (p.diff || /^(edit|multiedit|multi_edit|write|apply_patch|patch)$/.test(tool)) return "file";
    if (p.command || /^(bash|shell|powershell|exec)$/.test(tool)) return "command";
    if (/fetch|download|browser|web|sourcegraph/.test(tool)) return "web";
    return "generic";
  }
  function permissionView(p) {
    const wrap = el("div");
    const kind = permissionKind(p);
    const h = el("h2", "display", kind === "generic" ? t("perm_title_generic", p.tool) : t("perm_title_" + kind));
    h.id = "pending-h";
    h.tabIndex = -1;
    wrap.append(h);
    if (p.description) wrap.append(el("p", "lead", p.description));
    const card = el("div", "detail-card");
    const target = el("div", "detail-target");
    const value = kind === "command" ? p.path : p.file_path || p.path;
    if (value || kind === "command") {
      target.append(icon(kind === "command" ? "terminal" : kind === "web" ? "globe" : kind === "file" ? "file" : "shield"));
      const txt = el("div");
      txt.className = "target-text";
      if (kind === "command") {
        txt.append(el("div", "label", t("target_command")));
        if (p.command) txt.append(el("pre", "cmd", p.command));
        if (p.path) txt.append(el("div", "label", t("target_dir")), el("div", "value", p.path));
      } else {
        txt.append(el("div", "label", kind === "file" ? t("target_file") : t("target")), el("div", "value", value));
      }
      target.append(txt);
      card.append(target);
      card.append(el("hr"));
    }
    card.append(el("p", "muted small", t("tool_action", p.tool + (p.action ? " · " + p.action : ""))));
    card.append(el("p", "scope", t("scope_note")));
    if (p.diff) {
      const toggle = button("link-btn");
      const label = el("span", "", t("show_changes"));
      toggle.append(label);
      if (p.additions !== undefined) toggle.append(el("span", "muted small", t("changes_count", p.additions || 0, p.removals || 0)));
      toggle.append(icon("down"));
      toggle.setAttribute("aria-expanded", "false");
      const pre = el("pre", "diff hidden");
      pre.tabIndex = 0;
      pre.id = "perm-diff";
      toggle.setAttribute("aria-controls", "perm-diff");
      for (const line of p.diff.split("\n")) {
        if (line.startsWith("---") || line.startsWith("+++")) continue;
        pre.append(el("span", line.startsWith("+") ? "add" : line.startsWith("-") ? "del" : line.startsWith("@@") ? "hunk" : "", line || " "));
      }
      toggle.addEventListener("click", () => {
        const now = pre.classList.contains("hidden");
        pre.classList.toggle("hidden", !now);
        label.textContent = now ? t("hide_changes") : t("show_changes");
        toggle.setAttribute("aria-expanded", String(now));
      });
      card.append(toggle, pre);
    }
    wrap.append(card);
    const actions = el("div", "actions");
    const result = el("p", "form-error result hidden");
    result.setAttribute("role", "alert");
    const online = state.conn === "connected";
    const buttons = [];
    for (const [decision, cls] of [["allow", "primary"], ["allow_session", "secondary"], ["deny", "secondary"]]) {
      const b = button("btn block " + cls, t(decision));
      b.dataset.decision = decision;
      b.disabled = !online;
      b.addEventListener("click", () => answerPermission(p, decision, b, buttons, result));
      buttons.push(b);
      actions.append(b);
    }
    wrap.append(actions, result);
    wrap.append(el("p", "pending-foot", online ? t("pending_foot") : t("answer_offline")));
    return wrap;
  }
  async function answerPermission(p, decision, b, buttons, result) {
    if (state.answering || state.conn !== "connected") return;
    state.answering = true;
    buttons.forEach((x) => { x.disabled = true; });
    b.classList.add("busy");
    result.classList.add("hidden");
    try {
      await act("/api/permissions/" + encodeURIComponent(p.id), { decision, session_id: p.session_id, tool_call_id: p.tool_call_id });
      dropPending("p", p.id);
      toast(decision === "deny" ? t("perm_denied") : t("perm_allowed"));
    } catch (e) {
      if (isStale(e)) {
        dropPending("p", p.id);
        toast(t("stale"));
      } else {
        result.textContent = t("failed") + ": " + e.message;
        result.classList.remove("hidden");
        buttons.forEach((x) => { x.disabled = state.conn !== "connected"; });
        if (!e.status) setConn("offline");
      }
    } finally {
      b.classList.remove("busy");
      state.answering = false;
      if (state.current) loadTask(state.current).catch(() => {});
    }
  }
  function dropPending(kind, id) {
    const d = state.detail;
    if (!d) return;
    if (kind === "p") d.permissions = (d.permissions || []).filter((x) => x.id !== id);
    else if (kind === "c") d.credentials = (d.credentials || []).filter((x) => x.id !== id);
    else d.questions = (d.questions || []).filter((x) => x.id !== id);
    if (!(d.permissions || []).length && !(d.questions || []).length && !(d.credentials || []).length) state.pendingOpen = false;
    state.paneKey = "";
    renderTaskChrome();
  }

  function questionView(q) {
    const key = questionKey(q);
    const draft = state.qDrafts.get(key) || {};
    state.qDrafts.set(key, draft);
    const single = q.questions.length === 1;
    const form = el("form");
    form.noValidate = true;
    form.dataset.request = key;
    const h = el("h2", "display", t("q_title"));
    h.id = "pending-h";
    h.tabIndex = -1;
    form.append(h);
    form.append(el("p", "lead", single ? q.questions[0].question : q.confirm_description || t("q_multi_lead", q.questions.length)));
    const online = state.conn === "connected";
    const readers = [];
    q.questions.forEach((item, n) => {
      const dr = draft[item.id] || (draft[item.id] = { sel: [], text: "", note: "" });
      const fs = el("fieldset", "q");
      fs.dataset.question = item.id;
      const lg = el("legend", single ? "" : "big", single ? item.label || t("your_answer") : item.question);
      lg.id = "q-" + n + "-legend";
      fs.append(lg);
      if (item.description) fs.append(el("p", "q-desc", item.description));
      const name = "q-" + n;
      const opts = item.type === "yes_no" ? [{ id: "true", label: t("yes") }, { id: "false", label: t("no") }] : item.choices || [];
      if (item.type === "yes_no" || item.type === "single_choice" || item.type === "multi_choice") {
        for (const ch of opts) {
          const lab = el("label", "option");
          const input = el("input");
          input.type = item.type === "multi_choice" ? "checkbox" : "radio";
          input.name = name;
          input.value = ch.id;
          input.checked = dr.sel.includes(ch.id);
          input.addEventListener("change", () => {
            dr.sel = Array.from(fs.querySelectorAll('input[name="' + name + '"]:checked'), (x) => x.value);
            clearQError(fs);
          });
          const txt = el("span");
          txt.append(el("span", "opt-label", ch.label));
          if (ch.description) txt.append(el("span", "opt-desc", ch.description));
          lab.append(input, txt);
          fs.append(lab);
        }
      } else {
        const id = "q-" + n + "-text";
        const lab = el("label", "sr-only", item.question);
        lab.htmlFor = id;
        const ta = el("textarea", "input");
        ta.id = id;
        ta.rows = 3;
        ta.maxLength = 4000;
        ta.placeholder = t("free_placeholder");
        ta.value = dr.text;
        ta.setAttribute("aria-describedby", lg.id);
        ta.addEventListener("input", () => { dr.text = ta.value; clearQError(fs); });
        fs.append(lab, ta);
      }
      // The note reaches the model with the answer (question.Answer.Notes).
      const nid = "q-" + n + "-note";
      const nl = el("label", "field", t("note_label"));
      nl.htmlFor = nid;
      const note = el("textarea", "input");
      note.id = nid;
      note.rows = 2;
      note.maxLength = 2000;
      note.placeholder = t("note_placeholder");
      note.value = dr.note;
      note.addEventListener("input", () => { dr.note = note.value; });
      fs.append(nl, note);
      const err = el("p", "q-error hidden");
      err.id = "q-" + n + "-error";
      fs.append(err);
      form.append(fs);
      readers.push(() => {
        let a = null;
        if (item.type === "yes_no") a = dr.sel.length ? { question_id: item.id, yes: dr.sel[0] === "true" } : null;
        else if (item.type === "single_choice" || item.type === "multi_choice") a = dr.sel.length ? { question_id: item.id, selected_ids: dr.sel.slice() } : null;
        else a = dr.text.trim() ? { question_id: item.id, fill_in_text: dr.text.trim() } : null;
        if (a && dr.note.trim()) a.notes = { _question: dr.note.trim() };
        return { fs, err, a };
      });
    });
    const actions = el("div", "actions");
    const submit = button("btn primary block", t("submit_answer"), "submit");
    const cancel = button("btn secondary block", t("cancel_question"));
    submit.disabled = cancel.disabled = !online;
    actions.append(submit, cancel);
    const result = el("p", "form-error result hidden");
    result.setAttribute("role", "alert");
    form.append(actions, result, el("p", "pending-foot", online ? t("pending_foot") : t("answer_offline")));
    const send = async (body, b, done) => {
      if (state.answering || state.conn !== "connected") return;
      state.answering = true;
      submit.disabled = cancel.disabled = true;
      b.classList.add("busy");
      result.classList.add("hidden");
      try {
        await act("/api/questions/" + encodeURIComponent(q.id), body);
        state.qDrafts.delete(key);
        dropPending("q", q.id);
        toast(done);
      } catch (e) {
        if (isStale(e)) { state.qDrafts.delete(key); dropPending("q", q.id); toast(t("stale")); }
        else {
          result.textContent = t("failed") + ": " + e.message;
          result.classList.remove("hidden");
          submit.disabled = cancel.disabled = state.conn !== "connected";
          if (!e.status) setConn("offline");
        }
      } finally {
        b.classList.remove("busy");
        state.answering = false;
        if (state.current) loadTask(state.current).catch(() => {});
      }
    };
    form.addEventListener("submit", (ev) => {
      ev.preventDefault();
      const rs = readers.map((r) => r());
      const missing = rs.filter((r) => !r.a);
      for (const r of rs) if (!r.a) setQError(r.fs, r.err);
      if (missing.length) {
        result.textContent = t("missing_answers");
        result.classList.remove("hidden");
        const first = missing[0].fs.querySelector("input, textarea");
        if (first) first.focus();
        return;
      }
      send({ session_id: q.session_id, answers: rs.map((r) => r.a) }, submit, t("answer_sent"));
    });
    cancel.addEventListener("click", () => send({ session_id: q.session_id, cancel: true }, cancel, t("question_cancelled")));
    return form;
  }
  function setQError(fs, err) {
    err.replaceChildren(icon("alert"), document.createTextNode(t("missing_answer")));
    err.classList.remove("hidden");
    fs.querySelectorAll("input, textarea:not([id$='-note'])").forEach((i) => { i.setAttribute("aria-invalid", "true"); i.setAttribute("aria-errormessage", err.id); });
  }
  function clearQError(fs) {
    fs.querySelector(".q-error").classList.add("hidden");
    fs.querySelectorAll("[aria-invalid]").forEach((i) => i.removeAttribute("aria-invalid"));
  }

  // ---------- Secure credential card ----------
  // The typed value lives only in this input element. It is sent once, in
  // the body of one POST, and never stored in drafts, storage or the chat.
  function fmtLeft(ms) {
    const sec = Math.max(0, Math.round(ms / 1000));
    return Math.floor(sec / 60) + ":" + String(sec % 60).padStart(2, "0");
  }
  let credTimer = null;
  function credentialView(c) {
    const form = el("form", "cred-form");
    form.noValidate = true;
    form.dataset.credential = c.id;
    form.autocomplete = "off";
    const h = el("h2", "display", t("cred_title", c.service || c.origin));
    h.id = "pending-h";
    h.tabIndex = -1;
    form.append(h, el("p", "lead", t("cred_lead")));
    const card = el("div", "detail-card");
    const target = el("div", "detail-target");
    target.append(icon("key"));
    const txt = el("div", "target-text");
    txt.append(el("div", "label", t("cred_service")), el("div", "value", c.service || ""));
    txt.append(el("div", "label", t("cred_origin")), el("div", "value", c.origin));
    if (c.account) txt.append(el("div", "label", t("cred_account")), el("div", "value", c.account));
    target.append(txt);
    card.append(target);
    form.append(card);
    const id = "cred-" + c.id;
    const lab = el("label", "field", t("cred_password"));
    lab.htmlFor = id;
    const row = el("div", "secret-row");
    const input = el("input", "input");
    input.id = id;
    input.type = "password";
    input.autocomplete = "off";
    input.setAttribute("autocapitalize", "off");
    input.setAttribute("autocorrect", "off");
    input.spellcheck = false;
    input.maxLength = 4096;
    input.setAttribute("enterkeyhint", "done");
    const eye = button("icon-btn");
    eye.setAttribute("aria-pressed", "false");
    eye.setAttribute("aria-label", t("cred_show"));
    eye.title = t("cred_show");
    eye.append(icon("eye"));
    eye.addEventListener("click", () => {
      const show = input.type === "password";
      input.type = show ? "text" : "password";
      eye.setAttribute("aria-pressed", String(show));
      eye.setAttribute("aria-label", t(show ? "cred_hide" : "cred_show"));
      eye.title = t(show ? "cred_hide" : "cred_show");
      eye.replaceChildren(icon(show ? "eye-off" : "eye"));
      input.focus({ preventScroll: true });
    });
    row.append(input, eye);
    form.append(lab, row);
    let persist = null;
    if (c.can_persist) {
      const pl = el("label", "check-row");
      persist = el("input");
      persist.type = "checkbox";
      pl.append(persist, el("span", "", t("cred_persist")));
      form.append(pl);
    }
    const expiry = el("p", "cred-expiry");
    expiry.setAttribute("aria-live", "off");
    form.append(expiry);
    const actions = el("div", "actions");
    const use = button("btn primary block", t("cred_use"), "submit");
    use.dataset.role = "use";
    const cancel = button("btn secondary block", t("cred_cancel"));
    actions.append(use, cancel);
    const result = el("p", "form-error result hidden");
    result.setAttribute("role", "alert");
    form.append(actions, result, el("p", "cred-note", t("cred_note")), el("p", "cred-note", t("cred_verify_note")));
    const expired = () => Date.now() >= c.expires;
    const tick = () => {
      if (!form.isConnected) { clearInterval(credTimer); credTimer = null; return; }
      if (expired()) {
        input.value = "";
        input.disabled = true;
        use.disabled = true;
        expiry.textContent = t("cred_expired");
        clearInterval(credTimer);
        credTimer = null;
        return;
      }
      expiry.textContent = t("cred_expires", fmtLeft(c.expires - Date.now()));
    };
    clearInterval(credTimer);
    credTimer = setInterval(tick, 1000);
    tick();
    const send = async (body, b) => {
      // One request per card at a time; a double tap or a retry after a
      // dropped connection reuses the same idempotency key.
      if (state.credBusy.has(c.id) || state.conn !== "connected") return;
      state.credBusy.add(c.id);
      use.disabled = cancel.disabled = true;
      b.classList.add("busy");
      result.classList.add("hidden");
      try {
        await act("/api/credentials/" + encodeURIComponent(c.id), body);
        input.value = "";
        dropPending("c", c.id);
        toast(body.cancel ? t("cred_cancelled") : t("cred_sent"));
      } catch (e) {
        if (e.code === "expired" || isStale(e) || e.code === "already_provided") {
          input.value = "";
          dropPending("c", c.id);
          toast(e.code === "expired" ? t("cred_expired") : t("stale"));
        } else {
          result.textContent = t("failed") + ": " + e.message;
          result.classList.remove("hidden");
          use.disabled = cancel.disabled = state.conn !== "connected" || expired();
          if (!e.status) setConn("offline");
        }
      } finally {
        body.secret = "";
        b.classList.remove("busy");
        state.credBusy.delete(c.id);
        if (state.current) loadTask(state.current).catch(() => {});
      }
    };
    form.addEventListener("submit", (ev) => {
      ev.preventDefault();
      if (!input.value) {
        result.textContent = t("cred_empty");
        result.classList.remove("hidden");
        input.setAttribute("aria-invalid", "true");
        input.focus();
        return;
      }
      input.removeAttribute("aria-invalid");
      send({ session_id: c.session_id, secret: input.value, persist: !!(persist && persist.checked) }, use);
    });
    cancel.addEventListener("click", () => { input.value = ""; send({ session_id: c.session_id, cancel: true }, cancel); });
    syncCredentialForm(form);
    return form;
  }
  function syncCredentialForm(form) {
    form = form || document.querySelector("form.cred-form");
    if (!form) return;
    const online = state.conn === "connected";
    const busy = state.credBusy.has(form.dataset.credential);
    form.querySelectorAll("button.btn").forEach((b) => { if (!busy) b.disabled = !online; });
    const input = form.querySelector("input.input");
    if (input && input.disabled) form.querySelector('button[data-role="use"]').disabled = true;
  }

  // ---------- Returned control ----------
  function controlCard(d) {
    const c = el("div", "status-card control-card");
    const h = el("div", "status-head");
    h.append(icon("hand"));
    const tx = el("div");
    tx.append(el("strong", "", t("ctl_title")));
    h.append(tx);
    c.append(h);
    if (d.interaction.reason) {
      const r = el("p", "reason");
      r.append(el("span", "muted", t("ctl_reason") + " "), document.createTextNode(d.interaction.reason));
      c.append(r);
    }
    const b = button("btn primary block", t("ctl_return"));
    b.id = "return-control";
    b.disabled = state.conn !== "connected";
    b.addEventListener("click", () => returnControl(b));
    c.append(b, el("p", "fine", d.interaction.canceled ? t("ctl_canceled_note") : t("ctl_note")));
    return c;
  }
  async function returnControl(b) {
    const d = state.detail;
    if (!d || !d.workflow || !d.workflow.available || state.conn !== "connected") return;
    b.disabled = true;
    b.classList.add("busy");
    try {
      const r = await act("/api/sessions/" + encodeURIComponent(state.current) + "/control", { action: "interaction_resume", revision: d.workflow.revision });
      toast(r && r.canceled ? t("ctl_canceled") : t("ctl_returned"));
    } catch (e) {
      toast(e.code === "not_paused" ? t("ctl_already") : isStale(e) ? t("stale") : t("failed") + ": " + e.message, !(isStale(e) || e.code === "not_paused"));
    } finally {
      b.classList.remove("busy");
      if (state.current) await loadTask(state.current).catch(() => {});
    }
  }

  // ---------- Chat / live screen view ----------
  function applyView(pendingOpen) {
    const screenView = !pendingOpen && state.view === "screen" && screen.open;
    $("scroll").classList.toggle("hidden", pendingOpen || screenView);
    $("composer").classList.toggle("hidden", pendingOpen || screenView);
    $("screen-pane").classList.toggle("hidden", !screenView);
    $("view-switch").classList.toggle("hidden", pendingOpen || !screen.open);
    $("tab-chat").setAttribute("aria-selected", String(!screenView));
    $("tab-screen").setAttribute("aria-selected", String(screenView));
    $("screen-btn").setAttribute("aria-pressed", String(screen.open));
    // The stream runs only while the screen is actually visible.
    if (screenView && !document.hidden) screenConnect();
    else if (screen.ctrl) screenDisconnect(screen.open ? "paused" : "stopped");
  }
  function setView(view) {
    state.view = view;
    applyView(state.pendingOpen && !!state.detail && pendingKeys(state.detail).length > 0);
    if (view === "chat" && nearBottom()) toBottom();
  }

  // ---------- Live screen ----------
  // Frames arrive on one authenticated fetch stream (see screen.go). The
  // phone keeps only the newest undecoded frame, so a slow phone shows the
  // latest picture instead of falling behind.
  const screen = {
    open: false, ctrl: null, conn: "idle", lastSeq: 0, rendered: [], lastRender: 0, lastStats: null,
    zoom: 1, retries: 0, retryTimer: null, staleTimer: null, decoding: false, pending: null, message: "", gaveUp: false,
    metrics: { frames: 0, latency: [], bytes: 0 },
  };
  window.__atlasScreen = screen;
  function screenAllowed() { return !!(state.me && state.me.screen_available && state.me.device && state.me.device.previews); }
  function openScreen() {
    if (!screenAllowed()) { toast(t("scr_off"), true); return; }
    screen.open = true;
    screen.gaveUp = false;
    screen.retries = 0;
    screen.message = "";
    setView("screen");
    renderScreenChrome();
  }
  function closeScreen() {
    screen.open = false;
    exitExpanded();
    screenDisconnect("stopped");
    setView("chat");
    renderScreenChrome();
  }
  function screenDisconnect(conn) {
    clearTimeout(screen.retryTimer);
    screen.retryTimer = null;
    if (screen.ctrl) screen.ctrl.abort();
    screen.ctrl = null;
    screen.pending = null;
    screen.conn = conn || "idle";
    renderScreenChrome();
  }
  async function screenConnect() {
    if (screen.ctrl || !screen.open || screen.gaveUp || document.hidden || !state.me) return;
    clearTimeout(screen.retryTimer);
    const ctrl = new AbortController();
    screen.ctrl = ctrl;
    screen.conn = "connecting";
    // A new connection starts fresh: nothing from an older stream replays.
    screen.lastSeq = 0;
    screen.drawnSeq = 0;
    screen.pending = null;
    renderScreenChrome();
    try {
      const resp = await fetch("/api/screen/stream", { headers: { "X-CSRF-Token": state.csrf }, credentials: "same-origin", cache: "no-store", signal: ctrl.signal });
      if (!resp.ok) {
        let code = "", message = resp.statusText;
        try { const j = await resp.json(); code = j.error.code; message = j.error.message; } catch (_) {}
        if (resp.status === 401) { screen.open = false; screenDisconnect("stopped"); startPairing("expired"); return; }
        if (code === "previews_off") { screen.message = t("scr_off"); screen.gaveUp = true; throw Object.assign(new Error(message), { final: true }); }
        if (resp.status === 429) screen.message = t("scr_busy");
        throw new Error(message);
      }
      const reader = resp.body.getReader();
      let buf = new Uint8Array(0);
      for (;;) {
        const { value, done } = await reader.read();
        if (done) break;
        if (screen.ctrl !== ctrl) return;
        buf = concatBytes(buf, value);
        while (buf.length >= 32) {
          const dv = new DataView(buf.buffer, buf.byteOffset, buf.byteLength);
          if (buf[0] !== 65 || buf[1] !== 84 || buf[2] !== 83 || buf[3] !== 49) throw new Error("bad stream");
          const len = dv.getUint32(28);
          if (len > 4 << 20) throw new Error("frame too large");
          if (buf.length < 32 + len) break;
          const kind = buf[4];
          const seq = Number(dv.getBigUint64(8));
          const captured = Number(dv.getBigInt64(16)) / 1000;
          const w = dv.getUint16(24), h = dv.getUint16(26);
          const payload = buf.slice(32, 32 + len);
          buf = buf.slice(32 + len);
          screen.metrics.bytes += 32 + len;
          if (kind === 1) onScreenFrame(seq, captured, w, h, payload);
          else if (kind === 2) onScreenStatus(payload);
        }
      }
      throw new Error("stream ended");
    } catch (e) {
      if (screen.ctrl !== ctrl) return;
      screen.ctrl = null;
      if (ctrl.signal.aborted) return;
      if (e.final) { screen.conn = "error"; renderScreenChrome(); return; }
      scheduleScreenRetry();
    }
  }
  function concatBytes(a, b) {
    if (!a.length) return b;
    const out = new Uint8Array(a.length + b.length);
    out.set(a, 0);
    out.set(b, a.length);
    return out;
  }
  function scheduleScreenRetry() {
    if (!screen.open) return;
    if (screen.retries >= 8) { screen.gaveUp = true; screen.conn = "error"; screen.message = screen.message || t("scr_gave_up"); renderScreenChrome(); return; }
    const delay = Math.min(15000, 800 * 2 ** screen.retries) + Math.floor(Math.random() * 400);
    screen.retries++;
    screen.conn = "retrying";
    screen.retryAt = Date.now() + delay;
    renderScreenChrome();
    screen.retryTimer = setTimeout(() => { screen.retryTimer = null; screenConnect(); }, delay);
  }
  function onScreenStatus(payload) {
    let st = null;
    try { st = JSON.parse(new TextDecoder().decode(payload)); } catch (_) { return; }
    screen.lastStats = st;
    if (st.state === "revoked") { screen.open = false; screenDisconnect("stopped"); startPairing("unpaired"); return; }
    if (st.state === "previews_off") { screen.gaveUp = true; screen.message = t("scr_off"); screenDisconnect("error"); return; }
    if (st.state === "blank") screen.message = t("scr_blank");
    else if (st.state === "capture_error") screen.message = t("scr_capture_error", st.message || "");
    else screen.message = "";
    if (st.quality_change) $("screen-note").textContent = t("scr_quality", st.quality_change);
    renderScreenChrome();
  }
  function onScreenFrame(seq, captured, w, h, payload) {
    // Late or replayed frames never paint over a newer picture.
    if (seq <= screen.lastSeq) return;
    screen.lastSeq = seq;
    screen.retries = 0;
    screen.conn = "live";
    screen.pending = { seq, captured, w, h, payload };
    if (!screen.decoding) decodeNext();
  }
  async function decodeNext() {
    const f = screen.pending;
    if (!f) return;
    screen.pending = null;
    screen.decoding = true;
    try {
      const blob = new Blob([f.payload], { type: "image/jpeg" });
      let img;
      if (window.createImageBitmap) img = await createImageBitmap(blob);
      else img = await new Promise((res, rej) => { const i = new Image(); const u = URL.createObjectURL(blob); i.onload = () => { URL.revokeObjectURL(u); res(i); }; i.onerror = () => { URL.revokeObjectURL(u); rej(new Error("decode")); }; i.src = u; });
      if (screen.open && f.seq > (screen.drawnSeq || 0)) drawScreen(img, f);
      if (img.close) img.close();
    } catch (_) {
      // A corrupt frame is skipped; the next one replaces it.
    } finally {
      screen.decoding = false;
      if (screen.pending) decodeNext();
    }
  }
  function drawScreen(img, f) {
    const canvas = $("screen-canvas");
    const vp = $("screen-viewport");
    if (canvas.width !== f.w || canvas.height !== f.h) {
      // Keep the reader's relative position when the resolution changes.
      const rx = vp.scrollWidth ? vp.scrollLeft / vp.scrollWidth : 0, ry = vp.scrollHeight ? vp.scrollTop / vp.scrollHeight : 0;
      canvas.width = f.w;
      canvas.height = f.h;
      fitScreen();
      vp.scrollLeft = rx * vp.scrollWidth;
      vp.scrollTop = ry * vp.scrollHeight;
    }
    canvas.getContext("2d", { alpha: false }).drawImage(img, 0, 0, f.w, f.h);
    screen.drawnSeq = f.seq;
    const now = Date.now();
    screen.lastRender = now;
    screen.lastCapture = f.captured;
    screen.rendered.push(now);
    while (screen.rendered.length && now - screen.rendered[0] > 2000) screen.rendered.shift();
    screen.metrics.frames++;
    // Capture-to-render age by the two clocks; meaningful only when the
    // phone and computer clocks agree (tests run both on one machine).
    screen.metrics.latency.push(now - f.captured);
    if (screen.metrics.latency.length > 600) screen.metrics.latency.shift();
    if (!screen.chromeQueued) { screen.chromeQueued = true; requestAnimationFrame(() => { screen.chromeQueued = false; renderScreenChrome(); }); }
  }
  function measuredFPS() {
    const r = screen.rendered;
    if (r.length < 2) return 0;
    const span = (r[r.length - 1] - r[0]) / 1000;
    return span > 0 ? (r.length - 1) / span : 0;
  }
  function fitScreen() {
    const pane = $("screen-pane"), vp = $("screen-viewport"), canvas = $("screen-canvas");
    if (!pane.clientWidth || !pane.clientHeight) return;
    const style = getComputedStyle(pane);
    const children = [...pane.children].filter(el => {
      const s = getComputedStyle(el);
      return s.display !== "none" && s.position !== "absolute";
    });
    const otherHeight = children.filter(el => el !== vp).reduce((sum, el) => sum + el.getBoundingClientRect().height, 0);
    const width = Math.max(1, pane.clientWidth - parseFloat(style.paddingLeft) - parseFloat(style.paddingRight) - 2);
    const height = Math.max(1, pane.clientHeight - parseFloat(style.paddingTop) - parseFloat(style.paddingBottom) - otherHeight - parseFloat(style.rowGap) * (children.length - 1) - 2);
    // Fit the whole frame, then zoom inside this fixed, scrollable viewport.
    const scale = Math.min(width / canvas.width, height / canvas.height);
    vp.style.width = (canvas.width * scale + 2) + "px";
    vp.style.height = (canvas.height * scale + 2) + "px";
  }
  function renderScreenChrome() {
    if (!$("screen-pane")) return;
    fitScreen();
    const now = Date.now();
    const age = screen.lastRender ? (now - screen.lastRender) / 1000 : Infinity;
    const live = screen.conn === "live" && age < 2;
    const stale = screen.open && !live && screen.lastRender > 0;
    const label = { connecting: "scr_connecting", retrying: "scr_connecting", live: live ? "scr_live" : "scr_stale", paused: "scr_paused", stopped: "scr_stopped", error: "scr_error", idle: "scr_stopped" }[screen.conn] || "scr_stopped";
    $("screen-state").textContent = t(label);
    $("screen-dot").className = "dot " + (live ? "ok" : screen.conn === "error" ? "bad" : screen.conn === "connecting" || screen.conn === "retrying" || stale ? "warn" : "idle");
    const parts = [];
    if (live) parts.push(t("scr_fps", measuredFPS().toFixed(1)));
    if (screen.lastRender) parts.push(t("scr_age", Math.max(0, age).toFixed(age < 10 ? 1 : 0)));
    const canvas = $("screen-canvas");
    if (screen.lastRender) parts.push(t("scr_res", canvas.width, canvas.height));
    $("screen-metrics").textContent = parts.join(" · ");
    const st = screen.lastStats;
    if (st && live && st.capture_fps !== undefined) $("screen-note").textContent = t("scr_measured", Number(st.capture_fps).toFixed(0), Number(st.sent_fps || 0).toFixed(0), Math.round((st.bytes_per_sec || 0) / 1024));
    else if (!screen.lastRender) $("screen-note").textContent = t("scr_only_view");
    const vp = $("screen-viewport");
    vp.classList.toggle("stale", stale);
    let overlay = "";
    if (screen.message) overlay = screen.message;
    else if (screen.conn === "retrying") overlay = t("scr_retry_wait", Math.max(0, Math.ceil(((screen.retryAt || now) - now) / 1000)));
    else if (stale && screen.conn !== "paused") overlay = t("scr_stale_text", Math.round(age));
    else if (screen.conn === "error") overlay = t("scr_gave_up");
    $("screen-overlay").classList.toggle("hidden", !overlay || (live && !screen.message));
    $("screen-overlay-text").textContent = overlay;
    $("screen-retry").classList.toggle("hidden", !(screen.gaveUp || screen.conn === "error"));
    $("screen-zoom").textContent = Math.round(screen.zoom * 100) + "%";
    const exp = $("screen-pane").classList.contains("expanded") || document.fullscreenElement === $("screen-pane");
    $("screen-full").setAttribute("aria-label", t(exp ? "exit_fullscreen" : "fullscreen"));
    $("screen-full").title = t(exp ? "exit_fullscreen" : "fullscreen");
  }
  function startScreenClock() {
    clearInterval(screen.staleTimer);
    screen.staleTimer = setInterval(() => { if (screen.open && !document.hidden) renderScreenChrome(); }, 500);
  }
  function setZoom(z, cx, cy) {
    const vp = $("screen-viewport");
    const old = screen.zoom;
    z = Math.min(4, Math.max(1, z));
    if (z === old) return;
    // Zoom around a point (center by default) so the view does not jump.
    const px = cx === undefined ? vp.clientWidth / 2 : cx, py = cy === undefined ? vp.clientHeight / 2 : cy;
    const fx = (vp.scrollLeft + px) / vp.scrollWidth, fy = (vp.scrollTop + py) / vp.scrollHeight;
    screen.zoom = z;
    vp.style.setProperty("--zoom", String(z));
    vp.classList.toggle("zoomed", z > 1);
    vp.scrollLeft = fx * vp.scrollWidth - px;
    vp.scrollTop = fy * vp.scrollHeight - py;
    renderScreenChrome();
  }
  function exitExpanded() {
    $("screen-pane").classList.remove("expanded");
    if (document.fullscreenElement && document.exitFullscreen) document.exitFullscreen().catch(() => {});
  }
  function toggleFull() {
    const pane = $("screen-pane");
    if (document.fullscreenElement === pane || pane.classList.contains("expanded")) { exitExpanded(); renderScreenChrome(); return; }
    // iPhone Safari has no element full screen; a fixed overlay stands in.
    if (pane.requestFullscreen && !appleMobile) pane.requestFullscreen().catch(() => pane.classList.add("expanded")).finally(renderScreenChrome);
    else { pane.classList.add("expanded"); renderScreenChrome(); }
  }

  // ---------- Settings ----------
  function renderSettings() {
    const me = state.me;
    if (!me) return;
    $("set-device").textContent = me.device.name;
    $("set-paired").textContent = me.device.paired_at ? t("paired_on", new Date(me.device.paired_at).toLocaleDateString(locale(), { day: "numeric", month: "long", year: "numeric" })) : "";
    $("set-computer").textContent = computerName() + (me.computer && me.computer.os ? " · " + me.computer.os : "");
    $("set-fp").textContent = me.fingerprint || "";
    $("set-cert-note").textContent = t(me.tailscale ? "tailscale_note" : "certificate_note");
    $("set-version").textContent = me.version ? t("version", me.version) : "Atlas Remote";
    $("set-previews").textContent = !me.preview_available ? t("previews_unavailable") : me.device.previews ? t("previews_on") : t("previews_off");
    $("set-previews-note").textContent = !me.preview_available ? "" : me.device.previews ? t("previews_on_note") : t("previews_off_note");
    // In-app alerts remain available independently of browser permission.
    const n = $("notify");
    n.disabled = false;
    n.checked = store.get("atlas.notify") === "1";
    $("notify-note").textContent = t("notify_note");
    const installed = standalone();
    $("iphone-install").classList.toggle("hidden", !appleMobile || installed || inAppBrowser);
    $("android-install").classList.toggle("hidden", appleMobile || installed);
    $("install-details").classList.toggle("hidden", installed || inAppBrowser);
    $("install-section").classList.toggle("hidden", !installed && !appleMobile && !android);
    // Only a real beforeinstallprompt enables the button; otherwise the
    // browser menu is the way, and the text says so.
    $("install-prompt-wrap").classList.toggle("hidden", installed || !state.installPrompt);
    $("transfer-wrap").classList.toggle("hidden", installed || !appleMobile || inAppBrowser);
    $("install-summary").textContent = installed ? t("installed") : inAppBrowser ? t("install_inapp") : appleMobile ? t("install_ios_summary") : state.installPrompt ? "" : t("install_android_summary") + " " + t("install_android_none");
    applyTheme();
  }

  // ---------- Events ----------
  function notify(title, body) {
    try {
      if (store.get("atlas.notify") !== "1") return;
      if (!document.hidden) { toast(title + (body ? ": " + body : "")); return; }
      if ("Notification" in window && Notification.permission === "granted") new Notification(title, { body, tag: "atlas" });
    } catch (_) {}
  }
  let listFrame = 0;
  function onEvent(e) {
    // The stream resumes from the last seen sequence number; anything at or
    // below it was already applied, so replays never duplicate.
    if (e.seq && e.seq <= state.seq) return;
    state.seq = Math.max(state.seq, e.seq || 0);
    state.lastSync = Date.now();
    const s = state.sessions.get(e.session_id);
    switch (e.type) {
      case "session":
        state.sessions.set(e.session_id, Object.assign(s || {}, e.data));
        break;
      case "busy":
        if (s) s.busy = e.data.busy;
        break;
      case "permission":
        if (s) s.pending_permissions = (s.pending_permissions || 0) + 1;
        notify(t("announce_permission"), e.data.tool + ": " + (e.data.description || ""));
        if (state.current === e.session_id) announce(t("announce_permission"));
        break;
      case "permission_resolved":
        if (s) s.pending_permissions = Math.max(0, (s.pending_permissions || 1) - 1);
        break;
      case "question":
        if (s) s.pending_questions = (s.pending_questions || 0) + 1;
        notify(t("announce_question"), (e.data.questions && e.data.questions[0] && e.data.questions[0].question) || "");
        if (state.current === e.session_id) announce(t("announce_question"));
        break;
      case "question_resolved":
        if (s) s.pending_questions = Math.max(0, (s.pending_questions || 1) - 1);
        break;
      case "credential":
        if (s) s.pending_credentials = (s.pending_credentials || 0) + 1;
        notify(t("announce_credential"), (e.data && (e.data.service || e.data.origin)) || "");
        if (state.current === e.session_id) announce(t("announce_credential"));
        break;
      case "credential_resolved":
        if (s) s.pending_credentials = Math.max(0, (s.pending_credentials || 1) - 1);
        break;
      case "run_error": {
        const list = state.errors.get(e.session_id) || [];
        list.push(e.data.message);
        state.errors.set(e.session_id, list.slice(-3));
        break;
      }
    }
    if (!$("view-list").classList.contains("hidden")) {
      cancelAnimationFrame(listFrame);
      listFrame = requestAnimationFrame(renderList);
    }
    if (state.current === e.session_id && state.detail) {
      const d = state.detail;
      if (e.type === "message") {
        const msgs = d.messages || (d.messages = []);
        const i = msgs.findIndex((m) => m.id === e.data.id);
        if (i >= 0) msgs[i] = e.data; else msgs.push(e.data);
        if (msgs.length > 200) msgs.splice(0, msgs.length - 200);
        renderMessages(false);
        renderTaskChrome();
      } else if (e.type === "busy") {
        d.session.busy = e.data.busy;
        renderTaskChrome();
        if (!e.data.busy) scheduleReload();
      } else if (e.type === "run_error") {
        renderRunErrors();
      } else if (["permission", "permission_resolved", "question", "question_resolved", "credential", "credential_resolved", "control", "session"].includes(e.type)) {
        scheduleReload();
      }
    }
  }

  function connect() {
    if (state.es) state.es.close();
    state.es = null;
    if (!state.me || document.hidden) return;
    if (!navigator.onLine) { setConn("offline", "network"); return; }
    if (state.conn !== "connected") setConn("reconnecting");
    const es = new EventSource("/api/events?since=" + state.seq);
    state.es = es;
    es.addEventListener("open", () => { retryDelay = 1000; state.retries = 0; setConn("connected"); });
    es.addEventListener("update", (m) => { try { onEvent(JSON.parse(m.data)); } catch (_) {} });
    es.addEventListener("resync", async (m) => {
      try { state.seq = JSON.parse(m.data).seq || state.seq; } catch (_) {}
      await loadList().catch(() => {});
      if (state.current && !$("view-task").classList.contains("hidden")) await loadTask(state.current).catch(() => {});
    });
    es.addEventListener("revoked", () => { es.close(); startPairing("unpaired"); });
    es.addEventListener("error", () => {
      if (state.es !== es) return;
      if (!navigator.onLine) setConn("offline", "network");
      else if (state.conn === "connected") setConn("reconnecting");
      // The browser retries a dropped stream itself, but gives up after an
      // HTTP error such as 503 while the computer is offline.
      if (es.readyState === 2) {
        setConn("offline", navigator.onLine ? "computer" : "network");
        scheduleRetry(resumeConnection);
      }
    });
  }

  // iOS suspends web apps when locked or backgrounded. Refresh authentication
  // and snapshots before opening a new stream; never replay a user action.
  function resumeConnection() {
    if (document.hidden || !state.me) return Promise.resolve();
    if (!navigator.onLine) { setConn("offline", "network"); return Promise.resolve(); }
    if (refreshing) return refreshing;
    refreshing = (async () => {
      if (state.es) state.es.close();
      state.es = null;
      if (state.conn !== "connected") setConn("reconnecting");
      try {
        const me = await api("/api/me");
        if (!state.me) return;
        state.me = me;
        state.csrf = me.csrf;
        state.seq = Math.max(state.seq, me.seq || 0);
        const active = state.current;
        await loadList();
        if (active && state.current === active && !$("view-task").classList.contains("hidden")) {
          state.paneKey = "";
          await loadTask(active);
        }
        connect();
      } catch (e) {
        if (e.status === 401) startPairing("expired");
        else {
          setConn("offline", !navigator.onLine ? "network" : "computer");
          scheduleRetry(resumeConnection);
        }
      }
    })().finally(() => { refreshing = null; });
    return refreshing;
  }

  async function boot() {
    try {
      const me = await api("/api/me");
      state.me = me;
      state.csrf = me.csrf;
      if (me.language && T[me.language.slice(0, 2)]) lang = me.language.slice(0, 2);
      applyI18n();
      state.seq = me.seq || 0;
      state.retries = 0;
      history.replaceState({ view: "list" }, "", "/");
      show("list");
      setConn("reconnecting");
      await loadList().catch(() => {});
      connect();
    } catch (e) {
      if (e.status === 401) startPairing();
      else {
        state.listStatus = "error";
        setConn("offline", navigator.onLine ? "computer" : "network");
        show("list");
        scheduleRetry(boot);
      }
    }
  }

  // ---------- Pairing ----------
  function pairStage(stage) {
    for (const s of ["none", "invalid", "start", "wait", "done", "transfer"]) $("pair-" + s).classList.toggle("hidden", s !== stage && !(stage === "invalid" && s === "none"));
  }
  function startPairing(reason) {
    if (state.es) state.es.close();
    state.es = null;
    state.me = null;
    state.csrf = "";
    leaveTask();
    state.upload = null;
    state.seq = 0;
    state.sessions = new Map();
    state.listStatus = "loading";
    clearTimeout(resumeTimer);
    stopPairTimers();
    applyI18n();
    show("pair");
    state.conn = "offline";
    const nonce = pairNonce;
    $("pair-error").classList.add("hidden");
    $("transfer-error").classList.add("hidden");
    if (reason === "unpaired" || reason === "expired") {
      $("pair-invalid").querySelector("strong").textContent = t(reason + "_title");
      $("pair-invalid-text").textContent = t(reason);
      pairStage("invalid");
      // A Home Screen app cannot open a scanned QR link itself.
      if (standalone()) $("pair-transfer").classList.remove("hidden");
    } else if (nonce) {
      pairStage("start");
    } else if (standalone()) {
      // iOS gives Home Screen apps their own cookie store; scanning a QR
      // code would open Safari, not this app. A code from the paired
      // browser connects it instead of looping on the pairing screen.
      pairStage("transfer");
    } else {
      pairStage("none");
    }
    $("pair-name").value = store.get("atlas.name") || "";
    $("pair-start").onsubmit = (ev) => { ev.preventDefault(); requestPairing(nonce); };
  }
  async function requestPairing(nonce) {
    const name = $("pair-name").value.trim() || (appleMobile ? "iPhone" : android ? "Android" : "Phone");
    store.set("atlas.name", name);
    const go = $("pair-go");
    go.disabled = true;
    go.classList.add("busy");
    $("pair-error").classList.add("hidden");
    try {
      const resp = await fetch("/api/pair", { method: "POST", headers: { "Content-Type": "application/json" }, credentials: "same-origin", body: JSON.stringify({ nonce, name }) });
      let data = {};
      try { data = await resp.json(); } catch (_) {}
      if (!resp.ok) {
        const code = data.error && data.error.code;
        if (code === "pairing_invalid" || resp.status === 403) {
          history.replaceState(null, "", "/");
          pairNonce = null;
          $("pair-invalid").querySelector("strong").textContent = t("pair_invalid_title");
          $("pair-invalid-text").textContent = t("pair_invalid");
          pairStage("invalid");
          return;
        }
        throw new Error((data.error && data.error.message) || resp.statusText);
      }
      history.replaceState(null, "", "/");
      pairNonce = null;
      state.pair = { id: data.pending_id, poll: data.poll, expires: data.expires || Date.now() + 300000, cancelled: false };
      $("pair-code").textContent = data.code.slice(0, 3) + " " + data.code.slice(3);
      $("pair-code").setAttribute("aria-label", data.code.split("").join(" "));
      $("pair-os").textContent = data.computer_os || "";
      $("pair-sent-name").value = data.name || name;
      pairStage("wait");
      pairCountdown();
      pollPairing(state.pair);
    } catch (e) {
      $("pair-error").textContent = e instanceof TypeError ? t("pair_network") : t("failed") + ": " + e.message;
      $("pair-error").classList.remove("hidden");
    } finally {
      go.disabled = false;
      go.classList.remove("busy");
    }
  }
  let pairTick = null;
  let transferTimer = null;
  function stopPairTimers() { clearInterval(pairTick); pairTick = null; if (state.pair) state.pair.stopped = true; }
  function pairCountdown() {
    const update = () => {
      const p = state.pair;
      if (!p) return;
      const left = Math.max(0, Math.round((p.expires - Date.now()) / 1000));
      $("pair-status").textContent = t("pair_waiting_left", Math.floor(left / 60) + ":" + String(left % 60).padStart(2, "0"));
      if (left <= 0) { pairDone("expired"); }
    };
    clearInterval(pairTick);
    update();
    pairTick = setInterval(update, 1000);
  }
  function pairDone(kind, unsure) {
    stopPairTimers();
    const box = $("pair-done-box");
    box.className = "notice " + (kind === "rejected" || kind === "expired" ? "warn" : "");
    $("pair-done-title").textContent = t("pair_" + kind + "_title");
    $("pair-done-text").textContent = unsure ? t("pair_cancel_unsure") : t("pair_" + kind);
    $("pair-again").classList.remove("hidden");
    pairStage("done");
  }
  async function pairRequest(path, p) {
    const resp = await fetch(path, { method: "POST", headers: { "Content-Type": "application/json" }, credentials: "same-origin", body: JSON.stringify({ pending_id: p.id, poll: p.poll }) });
    let data = {};
    try { data = await resp.json(); } catch (_) {}
    return { resp, data };
  }
  async function pollPairing(p) {
    let delay = 1500;
    while (!p.stopped) {
      await new Promise((r) => setTimeout(r, delay));
      if (p.stopped) return;
      try {
        const { resp, data } = await pairRequest("/api/pair/poll", p);
        if (p.stopped) return;
        if (resp.status === 404) { pairDone("expired"); return; }
        if (!resp.ok) throw new Error(resp.statusText);
        delay = 1500;
        if (data.state === "accepted") { stopPairTimers(); state.pair = null; boot(); return; }
        if (data.state === "rejected" || data.state === "expired" || data.state === "cancelled") { pairDone(data.state); return; }
      } catch (_) {
        // A dropped network is not a decision; keep waiting until expiry.
        delay = Math.min(delay * 2, 10000);
      }
    }
  }
  async function cancelPairing() {
    const p = state.pair;
    if (!p) return;
    p.stopped = true;
    clearInterval(pairTick);
    const b = $("pair-cancel");
    b.disabled = true;
    try {
      const { resp, data } = await pairRequest("/api/pair/cancel", p);
      if (resp.ok && data.state === "cancelled") { pairDone("cancelled"); return; }
      // Already decided: report what really happened.
      const poll = await pairRequest("/api/pair/poll", p);
      if (poll.resp.ok && poll.data.state === "accepted") { state.pair = null; boot(); return; }
      pairDone(poll.resp.ok && poll.data.state === "rejected" ? "rejected" : "expired");
    } catch (_) {
      pairDone("cancelled", true);
    } finally {
      b.disabled = false;
    }
  }

  // ---------- Wiring ----------
  $("pair-help-btn").addEventListener("click", (e) => {
    const open = $("pair-help").classList.toggle("hidden") === false;
    e.currentTarget.setAttribute("aria-expanded", String(open));
  });
  $("pair-cancel").addEventListener("click", cancelPairing);
  $("pair-transfer").addEventListener("submit", async (ev) => {
    ev.preventDefault();
    const go = $("transfer-go");
    const code = $("transfer-code").value.trim();
    if (!code || go.disabled) return;
    go.disabled = true;
    go.classList.add("busy");
    $("transfer-error").classList.add("hidden");
    try {
      const resp = await fetch("/api/transfer/redeem", { method: "POST", headers: { "Content-Type": "application/json" }, credentials: "same-origin", cache: "no-store", body: JSON.stringify({ code }) });
      if (!resp.ok) throw Object.assign(new Error(t("transfer_invalid")), { status: resp.status });
      $("transfer-code").value = "";
      boot();
    } catch (e) {
      $("transfer-error").textContent = e.status ? t("transfer_invalid") : t("pair_network");
      $("transfer-error").classList.remove("hidden");
    } finally {
      go.disabled = false;
      go.classList.remove("busy");
    }
  });
  $("transfer-btn").addEventListener("click", async (e) => {
    const b = e.currentTarget;
    b.disabled = true;
    try {
      const data = await act("/api/transfer", {});
      const out = $("transfer-code-out");
      out.textContent = data.code;
      out.classList.remove("hidden");
      const note = $("transfer-code-note");
      note.classList.remove("hidden");
      const until = data.expires;
      clearInterval(transferTimer);
      const upd = () => {
        const left = until - Date.now();
        if (left <= 0) { out.classList.add("hidden"); note.classList.add("hidden"); clearInterval(transferTimer); return; }
        note.textContent = t("transfer_code_note") + " " + fmtLeft(left);
      };
      upd();
      transferTimer = setInterval(upd, 1000);
    } catch (err) {
      toast(t("failed") + ": " + err.message, true);
    } finally {
      b.disabled = false;
    }
  });
  $("install-btn").addEventListener("click", async () => {
    const p = state.installPrompt;
    if (!p) return;
    state.installPrompt = null;
    try {
      await p.prompt();
      await p.userChoice;
    } catch (_) {}
    // Success is reported by the appinstalled event, not by this tap.
    renderSettings();
  });
  window.addEventListener("beforeinstallprompt", (e) => {
    e.preventDefault();
    state.installPrompt = e;
    if (!$("view-settings").classList.contains("hidden")) renderSettings();
  });
  window.addEventListener("appinstalled", () => {
    state.installPrompt = null;
    toast(t("install_done"));
    if (!$("view-settings").classList.contains("hidden")) renderSettings();
  });
  $("update-reload").addEventListener("click", () => location.reload());
  $("pair-again").addEventListener("click", () => { $("pair-again").classList.add("hidden"); pairStage("none"); });
  $("settings-btn").addEventListener("click", () => navigate("settings"));
  $("host-row").addEventListener("click", () => navigate("settings"));
  $("settings-back").addEventListener("click", goBack);
  $("back").addEventListener("click", goBack);
  $("search").addEventListener("input", (e) => { state.query = e.target.value; renderList(); });
  $("waiting-banner").addEventListener("click", () => { state.pendingOpen = true; state.paneKey = ""; renderTaskChrome(); const h = $("pending-h"); if (h) h.focus(); });
  $("new-msgs").addEventListener("click", () => { haptic(); toBottom(); });
  $("scroll-bottom").addEventListener("click", () => { haptic(); toBottom(); });
  $("scroll").addEventListener("scroll", () => {
    if (nearBottom()) { state.unseen = false; $("new-msgs").classList.add("hidden"); }
    updateScrollFab();
  }, { passive: true });
  $("lightbox-close").addEventListener("click", closeLightbox);
  $("lightbox").addEventListener("click", (e) => { if (e.target === $("lightbox")) closeLightbox(); });
  $("model-name").addEventListener("click", openModelSheet);
  $("model-sheet-close").addEventListener("click", closeModelSheet);
  $("model-sheet").addEventListener("click", (e) => { if (e.target === $("model-sheet")) closeModelSheet(); });
  $("model-search").addEventListener("input", renderModelList);

  function closeMenu() { $("task-menu").classList.add("hidden"); $("menu-btn").setAttribute("aria-expanded", "false"); }
  $("menu-btn").addEventListener("click", (e) => {
    e.stopPropagation();
    const open = $("task-menu").classList.toggle("hidden") === false;
    $("menu-btn").setAttribute("aria-expanded", String(open));
    if (open) { const first = $("task-menu").querySelector("button:not(.hidden):not(:disabled)"); if (first) first.focus(); }
  });
  document.addEventListener("click", (e) => {
    if (!$("task-menu").contains(e.target)) closeMenu();
    if (!$("slash-menu").contains(e.target) && e.target !== $("prompt")) closeSlashMenu();
  });
  document.addEventListener("keydown", (e) => {
    if (e.key === "Escape") {
      if (!$("model-sheet").classList.contains("hidden")) { closeModelSheet(); return; }
      if (!$("slash-menu").classList.contains("hidden")) { closeSlashMenu(); return; }
      if (!$("lightbox").classList.contains("hidden")) { closeLightbox(); return; }
      if (!$("task-menu").classList.contains("hidden")) { closeMenu(); $("menu-btn").focus(); }
    }
  });
  $("m-pause").addEventListener("click", (e) => { closeMenu(); control("pause", e.currentTarget); });
  $("m-resume").addEventListener("click", (e) => { closeMenu(); control("resume", e.currentTarget); });
  $("m-refresh").addEventListener("click", () => { closeMenu(); manualRetry(); });
  $("m-screen").addEventListener("click", () => { closeMenu(); openScreen(); });
  $("screen-btn").addEventListener("click", () => { if (screen.open && state.view === "screen") closeScreen(); else openScreen(); });
  $("tab-chat").addEventListener("click", () => setView("chat"));
  $("tab-screen").addEventListener("click", () => { if (screen.open) setView("screen"); });
  $("screen-stop").addEventListener("click", closeScreen);
  $("screen-retry").addEventListener("click", () => { screen.gaveUp = false; screen.retries = 0; screen.message = ""; screenDisconnect("idle"); applyView(false); });
  $("screen-zoom-in").addEventListener("click", () => setZoom(screen.zoom * 1.5));
  $("screen-zoom-out").addEventListener("click", () => setZoom(screen.zoom / 1.5));
  $("screen-fit").addEventListener("click", () => setZoom(1));
  $("screen-full").addEventListener("click", toggleFull);
  $("screen-viewport").addEventListener("dblclick", (e) => {
    const r = e.currentTarget.getBoundingClientRect();
    setZoom(screen.zoom > 1 ? 1 : 2, e.clientX - r.left, e.clientY - r.top);
  });
  document.addEventListener("fullscreenchange", renderScreenChrome);
  if (window.ResizeObserver) {
    const observer = new ResizeObserver(fitScreen);
    observer.observe($("screen-pane"));
    observer.observe($("screen-pane").querySelector(".screen-tools"));
  }
  document.addEventListener("keydown", (e) => { if (e.key === "Escape" && $("screen-pane").classList.contains("expanded")) { exitExpanded(); renderScreenChrome(); } });
  startScreenClock();
  $("stop-btn").addEventListener("click", (e) => control("stop", e.currentTarget));
  $("m-preview").addEventListener("click", async () => {
    closeMenu();
    try {
      const resp = await fetch("/api/preview", { credentials: "same-origin", cache: "no-store" });
      if (!resp.ok) { let m = resp.statusText; try { m = (await resp.json()).error.message; } catch (_) {} throw new Error(m); }
      const img = $("preview-img");
      if (img.src) URL.revokeObjectURL(img.src);
      img.src = URL.createObjectURL(await resp.blob());
      img.alt = t("preview_alt", fmtClock(Date.now() / 1000));
      img.classList.remove("hidden");
      scroller().scrollTop = 0;
    } catch (e) { toast(t("failed") + ": " + e.message, true); }
  });

  $("prompt").addEventListener("input", () => { autoGrow(); saveDraft(); updateComposer(); state.slashIdx = 0; renderSlashMenu(); });
  $("prompt").addEventListener("keydown", (e) => {
    if (!$("slash-menu").classList.contains("hidden")) {
      const items = filteredSlashCommands();
      if (items.length) {
        if (e.key === "ArrowDown") { e.preventDefault(); state.slashIdx = (state.slashIdx + 1) % items.length; renderSlashMenu(); return; }
        if (e.key === "ArrowUp") { e.preventDefault(); state.slashIdx = (state.slashIdx - 1 + items.length) % items.length; renderSlashMenu(); return; }
        if ((e.key === "Enter" && !e.shiftKey) || e.key === "Tab") { e.preventDefault(); executeSlashCommand(items[state.slashIdx]); return; }
      }
    }
    if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) { e.preventDefault(); sendPrompt(); }
  });
  $("prompt").addEventListener("focus", () => { if (nearBottom()) setTimeout(toBottom, 250); });
  $("composer").addEventListener("submit", (e) => { e.preventDefault(); sendPrompt(); });
  $("attach").addEventListener("change", async (e) => {
    const f = e.target.files[0];
    e.target.value = "";
    if (!f || !state.current || state.conn !== "connected") return;
    if (state.upload && state.upload.previewUrl) URL.revokeObjectURL(state.upload.previewUrl);
    const up = { name: f.name, size: f.size, state: "uploading", previewUrl: f.type && f.type.startsWith("image/") ? URL.createObjectURL(f) : "" };
    state.upload = up;
    renderAttachment();
    updateComposer();
    const fd = new FormData();
    fd.append("file", f);
    try {
      const data = await act("/api/sessions/" + encodeURIComponent(state.current) + "/attachments", fd);
      if (state.upload !== up) return;
      Object.assign(up, { id: data.attachment_id, name: data.name, size: data.size, state: "ready" });
    } catch (err) {
      if (state.upload !== up) return;
      Object.assign(up, { state: "failed", error: err.message });
    }
    renderAttachment();
    updateComposer();
  });
  // Removing an unsent attachment drops it from this message; the computer
  // discards unused uploads after 30 minutes.
  $("attach-remove").addEventListener("click", () => {
    if (state.upload && state.upload.previewUrl) URL.revokeObjectURL(state.upload.previewUrl);
    state.upload = null;
    renderAttachment();
    updateComposer();
  });

  const SpeechRec = window.SpeechRecognition || window.webkitSpeechRecognition;
  if (SpeechRec) {
    $("mic-btn").classList.remove("hidden");
    let rec = null;
    let baseText = "";
    const stopRec = () => {
      if (rec) { try { rec.stop(); } catch (_) {} rec = null; }
      $("mic-btn").classList.remove("listening");
      $("mic-btn").setAttribute("aria-pressed", "false");
      if ($("composer-note").textContent === t("voice_listening")) $("composer-note").textContent = "";
    };
    $("mic-btn").addEventListener("click", () => {
      haptic();
      if (rec) { stopRec(); return; }
      rec = new SpeechRec();
      rec.lang = lang === "tr" ? "tr-TR" : "en-US";
      rec.interimResults = true;
      rec.continuous = false;
      baseText = $("prompt").value.trim();
      $("mic-btn").classList.add("listening");
      $("mic-btn").setAttribute("aria-pressed", "true");
      $("composer-note").textContent = t("voice_listening");
      rec.onresult = (ev) => {
        let txt = "";
        for (let i = 0; i < ev.results.length; i++) txt += ev.results[i][0].transcript;
        const ta = $("prompt");
        ta.value = (baseText ? baseText + " " : "") + txt.trim();
        autoGrow();
        saveDraft();
        updateComposer();
      };
      rec.onerror = stopRec;
      rec.onend = stopRec;
      try { rec.start(); } catch (_) { stopRec(); }
    });
  }

  document.querySelectorAll('input[name="theme"]').forEach((r) => r.addEventListener("change", () => {
    store.set("atlas.theme", r.value === "system" ? null : r.value);
    applyTheme();
  }));
  $("notify").addEventListener("change", async (e) => {
    const box = e.target;
    store.set("atlas.notify", box.checked ? "1" : "0");
    if (box.checked && !appleMobile && "Notification" in window && Notification.permission === "default") {
      try { await Notification.requestPermission(); } catch (_) {}
    }
    renderSettings();
  });
  $("logout").addEventListener("click", () => {
    const open = $("logout-confirm").classList.toggle("hidden") === false;
    $("logout").setAttribute("aria-expanded", String(open));
    $("logout-error").classList.add("hidden");
    if (open) $("logout-no").focus();
  });
  $("logout-no").addEventListener("click", () => { $("logout-confirm").classList.add("hidden"); $("logout").setAttribute("aria-expanded", "false"); $("logout").focus(); });
  $("logout-yes").addEventListener("click", async (e) => {
    const b = e.currentTarget;
    b.disabled = true;
    b.classList.add("busy");
    try {
      await act("/api/logout", {});
      $("logout-confirm").classList.add("hidden");
      startPairing("unpaired");
    } catch (err) {
      if (err.status !== 401) {
        $("logout-error").textContent = t("failed") + ": " + err.message;
        $("logout-error").classList.remove("hidden");
      }
    } finally {
      b.disabled = false;
      b.classList.remove("busy");
    }
  });

  // The chat fills the visual viewport, so the on-screen keyboard never
  // covers the last line or the send button.
  function fitViewport() {
    const vv = window.visualViewport;
    const h = vv ? vv.height : window.innerHeight;
    document.documentElement.style.setProperty("--app-h", Math.round(h) + "px");
    const c = $("composer");
    if (c) document.documentElement.style.setProperty("--composer-h", c.offsetHeight + "px");
  }
  if (window.visualViewport) {
    window.visualViewport.addEventListener("resize", fitViewport);
    window.visualViewport.addEventListener("scroll", () => { if (document.body.classList.contains("chat-open")) window.scrollTo(0, 0); });
  }
  window.addEventListener("resize", fitViewport);
  if (window.ResizeObserver) new ResizeObserver(fitViewport).observe($("composer"));
  fitViewport();

  window.addEventListener("online", () => {
    state.retries = 0;
    retryDelay = 1000;
    if (state.me) resumeConnection();
    else if ($("view-pair").classList.contains("hidden")) boot();
  });
  window.addEventListener("offline", () => { if (state.es) state.es.close(); state.es = null; if (state.me) setConn("offline", "network"); });
  document.addEventListener("visibilitychange", () => {
    if (!document.hidden) {
      resumeConnection();
      if (screen.open) { screen.gaveUp = false; screen.retries = 0; applyView(state.pendingOpen && !!state.detail && pendingKeys(state.detail).length > 0); }
    } else {
      stopTick();
      if (screen.ctrl) screenDisconnect("paused");
    }
  });
  window.addEventListener("pagehide", () => { if (state.es) state.es.close(); state.es = null; if (screen.ctrl) screenDisconnect("paused"); });
  window.addEventListener("pageshow", (e) => { if (e.persisted) resumeConnection(); });
  if ("serviceWorker" in navigator) {
    const hadController = !!navigator.serviceWorker.controller;
    navigator.serviceWorker.register("/sw.js", { scope: "/", updateViaCache: "none" }).then((reg) => {
      if (!reg || typeof reg.update !== "function") return;
      document.addEventListener("visibilitychange", () => { if (!document.hidden) Promise.resolve(reg.update()).catch(() => {}); });
    }).catch(() => {});
    // A new worker took over: offer a reload instead of forcing one, so a
    // half-typed answer is never lost.
    navigator.serviceWorker.addEventListener("controllerchange", () => { if (hadController) $("update-bar").classList.remove("hidden"); });
  }
  applyTheme();
  applyI18n();
  boot();
})();
