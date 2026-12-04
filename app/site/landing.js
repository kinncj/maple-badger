/* The landing page: colour theme, the release notice and the install command's copy button.
   Without this script the page still works. */
(function () {
  'use strict';
  var root = document.documentElement, KEY = 'maple-theme';

  /* Colour theme: the system's, unless the visitor picked light or dark (system -> light -> dark -> system). */
  var themeBtn = document.getElementById('theme');
  var mq = window.matchMedia ? window.matchMedia('(prefers-color-scheme: dark)') : null;
  function pref() { var t = null; try { t = localStorage.getItem(KEY); } catch (e) {} return t === 'light' || t === 'dark' ? t : 'system'; }
  function apply() {
    var p = pref(), t = p === 'system' ? (mq && mq.matches ? 'dark' : 'light') : p;
    root.setAttribute('data-theme', t);
    root.setAttribute('data-theme-pref', p);
    if (p === 'system') root.setAttribute('data-theme-auto', ''); else root.removeAttribute('data-theme-auto');
    var name = p === 'system' ? 'same as your system (' + t + ')' : p;
    themeBtn.setAttribute('title', 'Colour theme: ' + name + '. Click to change.');
    themeBtn.setAttribute('aria-label', 'Colour theme: ' + name + '. Activate to change.');
  }
  apply();
  if (mq) { var onSys = function () { if (pref() === 'system') apply(); }; if (mq.addEventListener) mq.addEventListener('change', onSys); else if (mq.addListener) mq.addListener(onSys); }
  themeBtn.addEventListener('click', function () {
    var next = {system: 'light', light: 'dark', dark: 'system'}[pref()];
    try { if (next === 'system') localStorage.removeItem(KEY); else localStorage.setItem(KEY, next); } catch (e) {}
    apply();
  });

  /* The release notice: dismissing it stores its version, so the inline script hides it before the first
     paint from then on, until a newer release is announced. */
  var relx = document.getElementById('relx');
  if (relx) relx.addEventListener('click', function () {
    try { localStorage.setItem('maple-release-dismissed', root.getAttribute('data-release') || ''); } catch (e) {}
    root.classList.add('rel-off');
    var home = document.querySelector('.top .brand');
    if (home) home.focus();
  });

  var pre = document.getElementById('cmd'), live = document.getElementById('copied'), copy = document.getElementById('copy');
  copy.addEventListener('click', function () {
    var text = pre.textContent.trim();
    function done(ok) {
      copy.textContent = ok ? 'Copied' : 'Press Ctrl+C';
      live.textContent = ok ? 'Copied to the clipboard' : 'Select the command and copy it';
      setTimeout(function () { copy.textContent = 'Copy'; }, 1600);
    }
    if (navigator.clipboard && window.isSecureContext) {
      navigator.clipboard.writeText(text).then(function () { done(true); }, function () { done(false); });
    } else {
      var r = document.createRange(); r.selectNodeContents(pre);
      var s = window.getSelection(); s.removeAllRanges(); s.addRange(r);
      var ok = false; try { ok = document.execCommand('copy'); } catch (e) {} done(ok);
    }
  });
})();
