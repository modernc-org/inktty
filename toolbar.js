/*
 * Copyright 2026 The Inktty Authors. All rights reserved.
 * Use of this source code is governed by a BSD-style
 * license that can be found in the LICENSE file.
 *
 * Injected by inktty after head.html. ES5 only.
 *
 * In the top-level page it adds a bar at the bottom of the window with keys
 * the on-screen keyboard lacks, and terminal tabs.
 *
 * Keys: each button sends its sequence with term.input(), which raises the
 * same onData event as typing; ttyd sends that to the shell. The arrows
 * follow the application cursor keys mode (DECCKM), as typed arrows do. A
 * button never takes the focus, so the on-screen keyboard stays as it is.
 *
 * Tabs: tab 1 is the page's own terminal. "+" adds a tab: an iframe of
 * this page with an extra inkttyTab=<n> query parameter (a page may not
 * frame its own URL), and so with its own WebSocket and its own shell. A
 * tab that prints while hidden gets a "*". The close button asks for a
 * second tap. Closing a tab, like closing the page, ends its shell (ttyd
 * sends SIGHUP). Hidden tabs use visibility, not display: a display:none
 * iframe has no size, and xterm would shrink its terminal to the minimum.
 */
(function () {
  'use strict';
  if (window.top !== window) return; // a tab's iframe: no bar of its own

  var BAR_HEIGHT = 48; // CSS px
  var report = window.__inkttyReport || function () {};

  var KEYS = [
    {label: 'Esc', seq: '\x1b'},
    {label: '\u21e7Tab', seq: '\x1b[Z'},
    {label: 'Tab', seq: '\t'},
    {label: '\u2190', arrow: 'D'},
    {label: '\u2193', arrow: 'B'},
    {label: '\u2191', arrow: 'A'},
    {label: '\u2192', arrow: 'C'},
    {label: '^C', seq: '\x03'},
    {label: 'Enter', seq: '\r'}
  ];

  var style = document.createElement('style');
  style.textContent =
    '#terminal-container{height:calc(100% - ' + BAR_HEIGHT + 'px)!important}' +
    '#inktty-bar{position:fixed;left:0;right:0;bottom:0;height:' + BAR_HEIGHT + 'px;' +
    'box-sizing:border-box;display:flex;align-items:stretch;overflow-x:auto;overflow-y:hidden;' +
    'background:#fff;color:#000;border-top:2px solid #000;z-index:1000;' +
    '-webkit-user-select:none;user-select:none;touch-action:manipulation;' +
    'font:bold 20px sans-serif}' +
    '#inktty-bar div{display:flex;align-items:stretch}' +
    '#inktty-bar button{flex:0 0 auto;min-width:52px;margin:4px 2px;padding:0 8px;' +
    'background:#fff;color:#000;border:1px solid #000;border-radius:4px;font:inherit}' +
    '#inktty-bar button.inktty-on{background:#000;color:#fff}' +
    '#inktty-bar .inktty-gap{flex:1 0 12px}' +
    '.inktty-tab{position:fixed;left:0;top:0;width:100%;height:calc(100% - ' + BAR_HEIGHT + 'px);' +
    'border:0;margin:0;padding:0;background:#fff;z-index:900;visibility:hidden}' +
    '.inktty-tab.inktty-on{visibility:visible}';
  document.head.appendChild(style);

  var tabs = []; // {n, frame (null for tab 1), marked, closed}
  var active = null;
  var nextN = 2;
  var bar, tabBox, plusBtn, closeBtn;
  var closeArmed = null, closeTimer = null;

  function button(label, onPress) {
    var b = document.createElement('button');
    b.type = 'button';
    b.tabIndex = -1;
    b.textContent = label;
    // Keep the focus, and so the on-screen keyboard, where it is.
    b.addEventListener('mousedown', function (e) { e.preventDefault(); });
    b.addEventListener('click', function (e) {
      e.preventDefault();
      onPress();
    });
    return b;
  }

  function termOf(tab) {
    var w = tab.frame ? tab.frame.contentWindow : window;
    var t = w && w.term;
    return t && typeof t.input === 'function' ? t : null;
  }

  function isTermTextarea(el) {
    return !!el && /(^|\s)xterm-helper-textarea(\s|$)/.test(String(el.className));
  }

  // Whether the keyboard focus is in tab's terminal.
  function focused(tab) {
    var el = document.activeElement;
    if (!tab.frame) return isTermTextarea(el);
    if (el !== tab.frame) return false;
    try {
      return isTermTextarea(tab.frame.contentDocument.activeElement);
    } catch (e) {
      return false;
    }
  }

  function sendKey(key) {
    var t = active && termOf(active);
    if (!t) return;
    var seq = key.seq;
    if (key.arrow) {
      seq = (t.modes && t.modes.applicationCursorKeysMode ? '\x1bO' : '\x1b[') + key.arrow;
    }
    t.input(seq, true);
  }

  function disarmClose() {
    closeArmed = null;
    if (closeTimer !== null) {
      clearTimeout(closeTimer);
      closeTimer = null;
    }
  }

  function show(tab) {
    if (tab === active) return;
    var hadFocus = false;
    if (active && !active.closed) {
      hadFocus = focused(active);
      var old = termOf(active);
      if (old) old.blur();
    }
    disarmClose();
    active = tab;
    tab.marked = false;
    tabs.forEach(function (t) {
      if (t.frame) t.frame.className = 'inktty-tab' + (t === tab ? ' inktty-on' : '');
    });
    render();
    var t = termOf(tab);
    if (t && hadFocus) t.focus();
  }

  // watch marks tab when its terminal prints while the tab is hidden.
  function watch(tab) {
    var tries = 0;
    var poll = function () {
      if (tab.closed) return;
      var t = termOf(tab);
      if (t && typeof t.onWriteParsed === 'function') {
        t.onWriteParsed(function () {
          if (tab !== active && !tab.marked && !tab.closed) {
            tab.marked = true;
            render();
          }
        });
        return;
      }
      if (++tries < 300) setTimeout(poll, 200); // up to a minute
    };
    poll();
  }

  function addTab() {
    var n = nextN++;
    var f = document.createElement('iframe');
    f.className = 'inktty-tab';
    f.title = 'tab ' + n;
    f.src = location.pathname + (location.search ? location.search + '&' : '?') + 'inkttyTab=' + n;
    document.body.appendChild(f);
    var tab = {n: n, frame: f, marked: false, closed: false};
    tabs.push(tab);
    watch(tab);
    show(tab);
    report('tab', 'open,' + n + ',tabs=' + tabs.length);
  }

  function closeTab(tab) {
    var i = tabs.indexOf(tab);
    if (i <= 0) return; // tab 1 is the page itself
    tab.closed = true;
    tabs.splice(i, 1);
    if (tab === active) {
      active = null;
      show(tabs[i - 1]);
    }
    tab.frame.parentNode.removeChild(tab.frame);
    render();
    report('tab', 'close,' + tab.n + ',tabs=' + tabs.length);
  }

  function pressClose() {
    var tab = active;
    if (!tab || !tab.frame) return;
    if (closeArmed === tab) {
      disarmClose();
      closeTab(tab);
      return;
    }
    disarmClose();
    closeArmed = tab;
    closeTimer = setTimeout(function () {
      closeTimer = null;
      closeArmed = null;
      render();
    }, 3000);
    render();
  }

  function render() {
    while (tabBox.firstChild) tabBox.removeChild(tabBox.firstChild);
    tabs.forEach(function (tab) {
      var b = button(tab.n + (tab.marked ? '*' : ''), function () { show(tab); });
      if (tab === active) b.className = 'inktty-on';
      tabBox.appendChild(b);
    });
    tabBox.appendChild(plusBtn);
    closeBtn.textContent = closeArmed && closeArmed === active ? '\u00d7?' : '\u00d7';
    closeBtn.className = closeArmed && closeArmed === active ? 'inktty-on' : '';
    closeBtn.style.visibility = active && active.frame ? 'visible' : 'hidden';
  }

  // If the on-screen keyboard only shrinks the visual viewport, keep the
  // bar above it. If it shrinks the window, this is a no-op.
  function place() {
    var vv = window.visualViewport, off = 0;
    if (vv && Math.abs(vv.scale - 1) < 0.01) {
      off = Math.max(0, Math.round(window.innerHeight - vv.offsetTop - vv.height));
    }
    bar.style.bottom = off + 'px';
  }

  var lastViewport = '', viewportTimer = null;
  function onViewport() {
    place();
    if (viewportTimer !== null) clearTimeout(viewportTimer);
    viewportTimer = setTimeout(function () {
      viewportTimer = null;
      var vv = window.visualViewport;
      var s = 'inner=' + window.innerWidth + 'x' + window.innerHeight +
        (vv ? ',vv=' + Math.round(vv.width) + 'x' + Math.round(vv.height) +
          '@' + Math.round(vv.offsetTop) + ',scale=' + vv.scale.toFixed(2) : '') +
        ',bar=' + bar.style.bottom;
      if (s !== lastViewport) {
        lastViewport = s;
        report('viewport', s);
      }
    }, 500);
  }

  function init() {
    bar = document.createElement('div');
    bar.id = 'inktty-bar';
    KEYS.forEach(function (k) {
      bar.appendChild(button(k.label, function () { sendKey(k); }));
    });
    var gap = document.createElement('span');
    gap.className = 'inktty-gap';
    bar.appendChild(gap);
    tabBox = document.createElement('div');
    bar.appendChild(tabBox);
    plusBtn = button('+', addTab);
    closeBtn = button('\u00d7', pressClose);
    bar.appendChild(closeBtn);
    document.body.appendChild(bar);

    tabs.push({n: 1, frame: null, marked: false, closed: false});
    active = tabs[0];
    watch(tabs[0]);
    render();

    window.addEventListener('resize', onViewport);
    if (window.visualViewport) {
      window.visualViewport.addEventListener('resize', onViewport);
      window.visualViewport.addEventListener('scroll', onViewport);
    }
    onViewport();
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', init);
  } else {
    init();
  }
})();
