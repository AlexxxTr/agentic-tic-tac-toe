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

// Game screen. Everything live sits inside #board, which htmx replaces on
// every state change (own move, websocket push), so all behaviour hangs off
// the stable #live container: a MutationObserver sees every swap no matter how
// it happens, and clicks/keys are delegated.
(function () {
  'use strict';

  var live = document.getElementById('live');
  if (!live) {
    return;
  }

  var COPIED_MS = 2000;
  var RECONNECT_GRACE_MS = 800;

  function game() {
    return live.querySelector('.game');
  }

  function marks() {
    return Array.prototype.map.call(live.querySelectorAll('.cell'), function (c) {
      return c.dataset.mark || '';
    });
  }

  // ---- placement animation + focus keeping ----

  var prevMarks = marks();
  var prevState = game() && game().dataset.state;
  var placedAt = {}; // cell index -> time its mark appeared
  var stateAt = 0; // time the state last changed
  // Our own move arrives twice (HTTP reply, then the websocket push) a few ms
  // apart; a swap inside this window keeps the animation going.
  var DUP_MS = 300;
  var CELEBRATE_MS = 2500;
  var FINISHED = { won: 1, lost: 1, draw: 1 };

  // A finished game is celebrated once per tab: reloading it stays quiet.
  function finishKey() {
    return 'ttt-done:' + location.pathname + ':' + marks().join('');
  }

  function celebrated(remember) {
    try {
      if (remember) {
        sessionStorage.setItem(finishKey(), '1');
        return true;
      }
      return sessionStorage.getItem(finishKey()) === '1';
    } catch (e) {
      return false;
    }
  }

  if (prevState in FINISHED) {
    if (celebrated(false)) {
      game().classList.add('still');
    } else {
      celebrated(true);
    }
  }

  var focusCell = null; // data-cell of the cell that last had focus inside the board

  live.addEventListener('focusin', function (e) {
    var t = e.target;
    if (t.dataset && t.dataset.cell !== undefined) {
      focusCell = t.dataset.cell;
    } else if (t.classList && t.classList.contains('grid')) {
      focusCell = 'grid';
    } else {
      focusCell = null;
    }
  });
  // Removing the focused button also fires focusout, so a blur cannot tell a
  // swap from the user leaving. Leaving is detected by pointer/Tab instead.
  document.addEventListener('pointerdown', function (e) {
    if (!e.target.closest || !e.target.closest('.game')) {
      focusCell = null;
    }
  });
  document.addEventListener('keydown', function (e) {
    if (e.key === 'Tab') {
      focusCell = null;
    }
  });

  function afterSwap() {
    var g = game();
    if (!g) {
      return;
    }
    var now = marks();
    var cells = g.querySelectorAll('.cell');
    var t = Date.now();
    now.forEach(function (m, i) {
      if (m && m !== prevMarks[i]) {
        placedAt[i] = t;
      }
      if (m && t - (placedAt[i] || 0) < DUP_MS) {
        cells[i].classList.add('placed');
      }
    });
    prevMarks = now;

    // One-shot celebrations only play when the state actually changed, not
    // when an unrelated update (e.g. a rematch offer) re-renders the board.
    if (g.dataset.state !== prevState) {
      stateAt = t;
      if (g.dataset.state in FINISHED) {
        celebrated(true);
      }
    } else if (t - stateAt > CELEBRATE_MS) {
      g.classList.add('still');
    }
    prevState = g.dataset.state;

    var active = document.activeElement;
    if (focusCell !== null && (!active || active === document.body)) {
      var target = focusCell === 'grid' ? null : g.querySelector('.cell[data-cell="' + focusCell + '"]:enabled');
      (target || g.querySelector('.grid')).focus({ preventScroll: true });
    }
  }

  new MutationObserver(function (records) {
    for (var i = 0; i < records.length; i++) {
      if (records[i].addedNodes.length) {
        afterSwap();
        return;
      }
    }
  }).observe(live, { childList: true });

  // ---- arrow-key navigation ----

  live.addEventListener('keydown', function (e) {
    var step = { ArrowLeft: -1, ArrowRight: 1, ArrowUp: -3, ArrowDown: 3 }[e.key];
    var t = e.target;
    if (!step || !t.classList || !(t.classList.contains('cell') || t.classList.contains('grid'))) {
      return;
    }
    var g = game();
    var enabled = g.querySelectorAll('.cell:enabled');
    if (!enabled.length) {
      return;
    }
    e.preventDefault();
    if (t.classList.contains('grid')) {
      enabled[0].focus();
      return;
    }
    var n = Number(t.dataset.cell);
    for (;;) {
      var next = n + step;
      var sideways = Math.abs(step) === 1;
      if (next < 0 || next > 8 || (sideways && Math.floor(next / 3) !== Math.floor(n / 3))) {
        return;
      }
      n = next;
      var c = g.querySelector('.cell[data-cell="' + n + '"]:enabled');
      if (c) {
        c.focus();
        return;
      }
    }
  });

  // ---- copy invite link ----

  var copyTimer = null;

  function selectText(el) {
    var range = document.createRange();
    range.selectNodeContents(el);
    var sel = window.getSelection();
    sel.removeAllRanges();
    sel.addRange(range);
  }

  function copyText(url) {
    if (navigator.clipboard && navigator.clipboard.writeText) {
      return navigator.clipboard.writeText(url);
    }
    return new Promise(function (resolve, reject) {
      var link = document.getElementById('share-link');
      if (!link) {
        reject(new Error('no link'));
        return;
      }
      selectText(link);
      if (document.execCommand && document.execCommand('copy')) {
        resolve();
      } else {
        reject(new Error('copy unsupported'));
      }
    });
  }

  function feedback(msg) {
    var el = document.getElementById('copy-status');
    if (!el) {
      return;
    }
    el.textContent = msg;
    clearTimeout(copyTimer);
    copyTimer = setTimeout(function () {
      var cur = document.getElementById('copy-status');
      if (cur) {
        cur.textContent = '';
      }
    }, COPIED_MS);
  }

  live.addEventListener('click', function (e) {
    var btn = e.target.closest && e.target.closest('#copy-link');
    if (!btn) {
      return;
    }
    copyText(btn.dataset.url).then(
      function () {
        feedback('Copied!');
      },
      function () {
        var link = document.getElementById('share-link');
        if (link) {
          selectText(link); // let the user copy by hand
        }
        feedback('Press Ctrl+C to copy');
      }
    );
  });

  // ---- connection indicator ----

  var conn = document.getElementById('connection');
  var connTimer = null;

  function offline() {
    if (connTimer || !conn) {
      return;
    }
    // Short grace so page navigations and quick reconnects do not flash.
    connTimer = setTimeout(function () {
      conn.textContent = 'Reconnecting…';
    }, RECONNECT_GRACE_MS);
  }

  function online() {
    clearTimeout(connTimer);
    connTimer = null;
    if (conn) {
      conn.textContent = '';
    }
  }

  document.body.addEventListener('htmx:wsClose', offline);
  document.body.addEventListener('htmx:wsError', offline);
  document.body.addEventListener('htmx:wsOpen', online);
})();
