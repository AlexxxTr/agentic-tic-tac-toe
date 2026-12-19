// Theme toggle: cycles System -> Light -> Dark and persists the choice in
// localStorage. The pre-paint script in base.html applies the stored value
// before first paint; this file only wires the button.
(function () {
  'use strict';

  var KEY = 'ttt-theme';
  var ORDER = ['system', 'light', 'dark'];
  var LABELS = {
    system: 'System',
    light: 'Light',
    dark: 'Dark'
  };

  var root = document.documentElement;
  var btn = document.getElementById('theme-toggle');

  function stored() {
    var v = null;
    try {
      v = localStorage.getItem(KEY);
    } catch (e) {
      // Storage may be blocked; fall back to system.
    }
    return ORDER.indexOf(v) >= 0 ? v : 'system';
  }

  function nextOf(v) {
    return ORDER[(ORDER.indexOf(v) + 1) % ORDER.length];
  }

  function apply(v) {
    root.dataset.theme = v;
    if (!btn) {
      return;
    }
    btn.querySelector('.theme-label').textContent = LABELS[v];
    btn.setAttribute('aria-label', 'Colour theme: ' + LABELS[v] + '. Switch to ' + LABELS[nextOf(v)]);
  }

  if (btn) {
    btn.addEventListener('click', function () {
      var next = nextOf(stored());
      try {
        localStorage.setItem(KEY, next);
      } catch (e) {
        // Not persisted; the choice still applies for this page.
      }
      apply(next);
    });
  }

  apply(stored());
})();
