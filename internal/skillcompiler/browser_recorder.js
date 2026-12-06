(function() {
  if (window.__atlasSkillRecorder && window.__atlasSkillRecorder.active) {
    return JSON.stringify({installed: true, existing: true});
  }

  var STORAGE_KEY = '__atlas_skill_recorder_events_v1';
  var MAX_EVENTS = 2000;
  var memEvents = [];

  var norm = function(s) { return String(s || '').replace(/\s+/g, ' ').trim(); };
  var clip = function(s, n) { s = norm(s); return s.length > n ? s.slice(0, n) : s; };

  var loadEvents = function() {
    try {
      var raw = window.sessionStorage && window.sessionStorage.getItem(STORAGE_KEY);
      if (raw) {
        var parsed = JSON.parse(raw);
        if (Array.isArray(parsed)) return parsed;
      }
    } catch (e) {}
    return memEvents.slice();
  };

  var saveEvents = function(list) {
    if (list.length > MAX_EVENTS) list = list.slice(list.length - MAX_EVENTS);
    memEvents = list;
    try {
      if (window.sessionStorage) {
        window.sessionStorage.setItem(STORAGE_KEY, JSON.stringify(list));
      }
    } catch (e) {}
  };

  var pushEvent = function(ev) {
    var list = loadEvents();
    ev.timestamp = new Date().toISOString();
    ev.url = location.href;
    ev.title = document.title || '';
    list.push(ev);
    saveEvents(list);
  };

  var byId = function(el, id) {
    var root = el.getRootNode ? el.getRootNode() : document;
    return (root.getElementById && root.getElementById(id)) || document.getElementById(id);
  };

  var labelled = function(el) {
    var ids = (el.getAttribute('aria-labelledby') || '').split(/\s+/).filter(Boolean);
    return norm(ids.map(function(id) { var n = byId(el, id); return n ? n.textContent : ''; }).join(' '));
  };

  var roleOf = function(el) {
    var role = el.getAttribute('role');
    if (role) return role.split(/\s+/)[0];
    var tag = el.tagName.toLowerCase();
    if (tag === 'a') return 'link';
    if (tag === 'select') return 'combobox';
    if (tag === 'textarea') return 'textbox';
    if (tag === 'button') return 'button';
    if (tag === 'summary') return 'button';
    if (tag === 'input') {
      var t = (el.getAttribute('type') || 'text').toLowerCase();
      if (t === 'checkbox' || t === 'radio') return t;
      if (t === 'submit' || t === 'button' || t === 'reset' || t === 'image') return 'button';
      if (t === 'range') return 'slider';
      if (t === 'number') return 'spinbutton';
      return 'textbox';
    }
    if (el.isContentEditable) return 'textbox';
    return tag;
  };

  var nameOf = function(el) {
    var tag = el.tagName.toLowerCase();
    var name = el.getAttribute('aria-label') || labelled(el);
    if (!name && el.labels && el.labels.length) {
      name = Array.from(el.labels).map(function(l) {
        if (!l.contains(el)) return l.innerText || l.textContent || '';
        var clone = l.cloneNode(true);
        clone.querySelectorAll('select,textarea,input,option,button').forEach(function(c) { c.remove(); });
        return clone.textContent || '';
      }).join(' ');
    }
    if (!name) name = el.getAttribute('placeholder') || el.getAttribute('alt') || el.getAttribute('title') || '';
    if (!name && tag !== 'input' && tag !== 'textarea' && tag !== 'select') name = el.innerText || el.textContent || '';
    if (!name && (el.type === 'submit' || el.type === 'button')) name = el.value || '';
    return clip(name, 120);
  };

  var cssEscape = function(s) {
    if (window.CSS && typeof window.CSS.escape === 'function') return window.CSS.escape(s);
    return String(s).replace(/([^\w-])/g, '\\$1');
  };

  var cssPathOf = function(el) {
    if (!el || el.nodeType !== 1) return '';
    var testId = el.getAttribute('data-testid') || el.getAttribute('data-test-id');
    if (testId) return '[data-testid="' + cssEscape(testId) + '"]';
    if (el.id) {
      var idSel = '#' + cssEscape(el.id);
      try {
        if (document.querySelectorAll(idSel).length === 1) return idSel;
      } catch (e) {}
    }
    var parts = [];
    var cur = el;
    for (var depth = 0; cur && cur.nodeType === 1 && depth < 6; cur = cur.parentElement, depth++) {
      var tag = cur.tagName.toLowerCase();
      if (cur.id) {
        parts.unshift('#' + cssEscape(cur.id));
        break;
      }
      var part = tag;
      var nameAttr = cur.getAttribute('name');
      if (nameAttr && (tag === 'input' || tag === 'select' || tag === 'textarea' || tag === 'button')) {
        part += '[name="' + cssEscape(nameAttr) + '"]';
      } else if (cur.parentElement) {
        var siblings = Array.from(cur.parentElement.children).filter(function(c) { return c.tagName === cur.tagName; });
        if (siblings.length > 1) {
          part += ':nth-of-type(' + (siblings.indexOf(cur) + 1) + ')';
        }
      }
      parts.unshift(part);
      if (tag === 'form' || tag === 'main' || tag === 'body') break;
    }
    return parts.join(' > ');
  };

  var isSensitiveEl = function(el) {
    if (!el || el.nodeType !== 1) return false;
    var tag = el.tagName.toLowerCase();
    if (tag === 'input') {
      var t = (el.getAttribute('type') || 'text').toLowerCase();
      if (t === 'password') return true;
    }
    var ac = (el.getAttribute('autocomplete') || '').toLowerCase();
    if (ac.indexOf('password') !== -1 || ac.indexOf('cc-number') !== -1 || ac.indexOf('cc-csc') !== -1) return true;
    var hint = ((el.getAttribute('name') || '') + ' ' + (el.id || '') + ' ' + (el.getAttribute('aria-label') || '')).toLowerCase();
    if (/(password|passwd|secret|api[_-]?key|token|cvv|ssn)/.test(hint)) return true;
    return false;
  };

  var selectorOf = function(el) {
    if (!el || el.nodeType !== 1) return {};
    var tag = el.tagName.toLowerCase();
    var text = '';
    if (tag !== 'input' && tag !== 'textarea' && tag !== 'select') {
      text = clip(el.innerText || el.textContent || '', 80);
    }
    return {
      test_id: el.getAttribute('data-testid') || el.getAttribute('data-test-id') || '',
      role: roleOf(el),
      accessible_name: nameOf(el),
      aria_label: el.getAttribute('aria-label') || '',
      id: el.id || '',
      name: el.getAttribute('name') || '',
      text: text,
      css: cssPathOf(el),
      tag: tag,
      input_type: tag === 'input' ? (el.getAttribute('type') || 'text').toLowerCase() : '',
      placeholder: el.getAttribute('placeholder') || ''
    };
  };

  var interactiveTarget = function(target) {
    if (!target || target.nodeType !== 1) return null;
    var match = target.closest && target.closest('a[href], button, input, textarea, select, summary, [role="button"], [role="link"], [role="checkbox"], [role="radio"], [role="tab"], [data-testid]');
    return match || target;
  };

  var onClick = function(e) {
    var el = interactiveTarget(e.target);
    if (!el) return;
    pushEvent({kind: 'click', selector: selectorOf(el)});
  };

  var onInput = function(e) {
    var el = e.target;
    if (!el || el.nodeType !== 1) return;
    var tag = el.tagName.toLowerCase();
    if (tag !== 'input' && tag !== 'textarea' && !el.isContentEditable) return;
    var sensitive = isSensitiveEl(el);
    var val = sensitive ? '[REDACTED_PASSWORD]' : (tag === 'input' || tag === 'textarea' ? String(el.value || '') : String(el.innerText || ''));
    pushEvent({kind: 'input', selector: selectorOf(el), value: val, sensitive: sensitive});
  };

  var onChange = function(e) {
    var el = e.target;
    if (!el || el.nodeType !== 1) return;
    var tag = el.tagName.toLowerCase();
    if (tag === 'select') {
      var val = String(el.value || '');
      var opt = el.options && el.selectedIndex >= 0 ? el.options[el.selectedIndex] : null;
      if (!val && opt) val = norm(opt.textContent || '');
      pushEvent({kind: 'select', selector: selectorOf(el), value: val});
    } else if (tag === 'input' && (el.type === 'checkbox' || el.type === 'radio')) {
      pushEvent({kind: 'click', selector: selectorOf(el), value: el.checked ? 'true' : 'false'});
    }
  };

  var onSubmit = function(e) {
    var el = e.target;
    if (!el || el.nodeType !== 1) return;
    pushEvent({kind: 'submit', selector: selectorOf(el)});
  };

  var onKeydown = function(e) {
    if (e.key !== 'Enter' && e.key !== 'Tab' && e.key !== 'Escape') return;
    var el = e.target && e.target.nodeType === 1 ? e.target : document.activeElement;
    pushEvent({kind: 'keydown', key: e.key, selector: el ? selectorOf(el) : {}});
  };

  var onNav = function() {
    pushEvent({kind: 'navigate'});
  };

  document.addEventListener('click', onClick, true);
  document.addEventListener('input', onInput, true);
  document.addEventListener('change', onChange, true);
  document.addEventListener('submit', onSubmit, true);
  document.addEventListener('keydown', onKeydown, true);
  window.addEventListener('popstate', onNav);
  window.addEventListener('hashchange', onNav);

  // Record initial page presence on attachment.
  pushEvent({kind: 'navigate'});

  window.__atlasSkillRecorder = {
    active: true,
    count: function() { return loadEvents().length; },
    drain: function() {
      var list = loadEvents();
      saveEvents([]);
      return JSON.stringify(list);
    },
    stop: function() {
      document.removeEventListener('click', onClick, true);
      document.removeEventListener('input', onInput, true);
      document.removeEventListener('change', onChange, true);
      document.removeEventListener('submit', onSubmit, true);
      document.removeEventListener('keydown', onKeydown, true);
      window.removeEventListener('popstate', onNav);
      window.removeEventListener('hashchange', onNav);
      var list = loadEvents();
      saveEvents([]);
      try { if (window.sessionStorage) window.sessionStorage.removeItem(STORAGE_KEY); } catch (e) {}
      window.__atlasSkillRecorder.active = false;
      return JSON.stringify(list);
    }
  };

  return JSON.stringify({installed: true, existing: false});
})();
