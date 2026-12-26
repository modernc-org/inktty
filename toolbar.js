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
 * new tab gets the lowest free number. There are at most MAX_TABS tabs. A
 * tab that prints while hidden gets a "*". The close button asks for a
 * second tap. Closing a tab, like closing the page, ends its shell (ttyd
 * sends SIGHUP). Hidden tabs use visibility, not display: a display:none
 * iframe has no size, and xterm would shrink its terminal to the minimum.
 *
 * On-screen keyboard: if it shrinks only the visual viewport, not the
 * window, the bar moves above it, and the active terminal shrinks to the
 * visible part of the window, so that no row stays behind the keyboard.
 * A hidden tab keeps its size until it is shown: resizing it would make
 * its program redraw, and so mark the tab. Besides the viewport's events,
 * a poll catches changes the browser didn't report.
 *
 * Drag scrolling, in every terminal: a vertical drag with one finger or
 * the pen scrolls the terminal, as a mouse wheel would, and the page
 * stays where it is.
 *
 * First focus, in every terminal: ttyd's page focuses its terminal, and
 * with it opens the on-screen keyboard, when its WebSocket opens. That
 * first focus waits until FOCUS_EARLIEST after the page started loading,
 * and a tab hidden by then doesn't take it. When the page starts to go
 * away, as on a reload, the terminal gives up the focus, so that the
 * keyboard closes and the next page doesn't inherit it.
 */
(function () {
  'use strict';
  var report = window.__inkttyReport || function () {};
  // Rows a drag moves per wheel step when the program gets wheel reports:
  // vim scrolls 3 lines per step by default ('mousescroll'), so the text
  // follows the finger.
  var WHEEL_ROWS = 3;
  // The page's own first focus of its terminal waits until this long after
  // the page started loading, giving a keyboard that is closing time to go.
  var FOCUS_EARLIEST = 1500; // ms

  deferFirstFocus(); // in a tab's iframe too
  dragScroll(); // in a tab's iframe too
  if (window.top !== window) return; // a tab's iframe: no bar of its own

  var BAR_HEIGHT = 48; // CSS px
  // At most this many tabs. With the DOM renderer, 8 worked on the device.
  // With the canvas renderer, its browser ran out of memory at the 5th
  // terminal and closed, ending every shell. inkttyMaxTabs=<n> in the
  // page's query sets another limit.
  var MAX_TABS = 8;
  // A terminal is fitted to the visible part of the window this long after
  // the last viewport change. Each fit resizes the pty, and the program in
  // it redraws: on e-ink, once is enough.
  var FIT_DELAY = 150; // ms
  // How often the viewport is checked for changes the browser didn't
  // report with an event. On the device, quick keyboard changes sometimes
  // left the bar lifted after the keyboard closed.
  var POLL_INTERVAL = 500; // ms

  var maxTabsQuery = /[?&]inkttyMaxTabs=([0-9]+)(?:&|$)/.exec(location.search);
  if (maxTabsQuery && +maxTabsQuery[1] >= 1) MAX_TABS = +maxTabsQuery[1];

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
    '-webkit-user-select:none;user-select:none;touch-action:pan-x;' +
    'font:bold 20px sans-serif}' +
    '#inktty-bar div{display:flex;align-items:stretch}' +
    // 8 tabs fit in 993 CSS px, the device's width, with room to spare
    // for wider fonts.
    '#inktty-bar button{flex:0 0 auto;min-width:42px;margin:4px 1px;padding:0 5px;' +
    'background:#fff;color:#000;border:1px solid #000;border-radius:4px;font:inherit}' +
    '#inktty-bar button.inktty-on{background:#000;color:#fff}' +
    '#inktty-bar button.inktty-off{color:#888;border-style:dashed}' +
    '#inktty-bar .inktty-gap{flex:1 0 12px}' +
    '.inktty-tab{position:fixed;left:0;top:0;width:100%;height:calc(100% - ' + BAR_HEIGHT + 'px);' +
    'border:0;margin:0;padding:0;background:#fff;z-index:900;visibility:hidden}' +
    '.inktty-tab.inktty-on{visibility:visible}';
  document.head.appendChild(style);

  // {n, frame (null for tab 1), marked, closed, geom}, sorted by n. geom
  // is the key of the geometry last applied to the tab.
  var tabs = [];
  var active = null;
  var bar, tabBox, plusBtn, closeBtn;
  var closeArmed = null, closeTimer = null;
  // The terminals' geometry. Both '' for the style sheet's: the window
  // above the bar. While the on-screen keyboard covers part of the window,
  // height is the visible part above the bar ('NNNpx'), and top the
  // visible part's offset if the browser panned it ('' or 'NNNpx').
  var geom = {top: '', height: '', key: '/'};
  var fitTimer = null;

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

  // fit gives tab's terminal the geometry geom.
  function fit(tab) {
    if (tab.closed || tab.geom === geom.key) return;
    if (tab.frame) {
      // The frame's page refits its terminal on its own resize event.
      tab.frame.style.top = geom.top;
      tab.frame.style.height = geom.height;
      tab.geom = geom.key;
      return;
    }
    var c = document.getElementById('terminal-container');
    if (!c) return;
    if (geom.height) {
      c.style.setProperty('height', geom.height, 'important');
    } else {
      c.style.removeProperty('height');
    }
    c.style.position = geom.top ? 'relative' : '';
    c.style.top = geom.top;
    tab.geom = geom.key;
    var t = window.term;
    if (t && typeof t.fit === 'function') t.fit();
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
    fit(tab);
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
    if (tabs.length >= MAX_TABS) {
      report('tab', 'full,tabs=' + tabs.length);
      return;
    }
    // The lowest free number. tabs[0] is tab 1, and tabs is sorted.
    var i = 1;
    while (i < tabs.length && tabs[i].n === i + 1) i++;
    var n = i + 1;
    var f = document.createElement('iframe');
    f.className = 'inktty-tab';
    f.title = 'tab ' + n;
    f.src = location.pathname + (location.search ? location.search + '&' : '?') + 'inkttyTab=' + n;
    document.body.appendChild(f);
    var tab = {n: n, frame: f, marked: false, closed: false, geom: '/'};
    tabs.splice(i, 0, tab);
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
    plusBtn.className = tabs.length >= MAX_TABS ? 'inktty-off' : '';
    tabBox.appendChild(plusBtn);
    closeBtn.textContent = closeArmed && closeArmed === active ? '\u00d7?' : '\u00d7';
    closeBtn.className = closeArmed && closeArmed === active ? 'inktty-on' : '';
    closeBtn.style.visibility = active && active.frame ? 'visible' : 'hidden';
  }

  // If the on-screen keyboard only shrinks the visual viewport, place
  // keeps the bar at the bottom of the visual viewport, above the keyboard,
  // and, after FIT_DELAY, fits the active terminal to the visual viewport
  // above the bar. If the browser pans the visual viewport, the terminal
  // follows it without a resize. If the keyboard shrinks the window
  // instead, this is a no-op: the page refits on the window's resize event.
  function place() {
    var vv = window.visualViewport, off = 0, top = 0, h = '';
    if (vv && Math.abs(vv.scale - 1) < 0.01) {
      top = Math.max(0, Math.round(vv.offsetTop));
      off = Math.max(0, Math.round(window.innerHeight - vv.offsetTop - vv.height));
      if (off > 0 || top > 0) h = Math.max(0, Math.round(vv.height) - BAR_HEIGHT) + 'px';
    }
    bar.style.bottom = off + 'px';
    var g = {top: h && top ? top + 'px' : '', height: h};
    g.key = g.top + '/' + g.height;
    if (g.key === geom.key) return;
    geom = g;
    if (fitTimer !== null) clearTimeout(fitTimer);
    fitTimer = setTimeout(function () {
      fitTimer = null;
      if (active) fit(active);
    }, FIT_DELAY);
  }

  function viewportKey() {
    var vv = window.visualViewport;
    return window.innerWidth + 'x' + window.innerHeight +
      (vv ? ',' + vv.width + 'x' + vv.height + '@' + vv.offsetTop + ',' + vv.scale : '');
  }

  // onViewport handles a viewport change, reported by an event or found by
  // the poll (byPoll).
  var lastViewport = '', viewportTimer = null, seenViewport = '', polled = false;
  function onViewport(byPoll) {
    seenViewport = viewportKey();
    if (byPoll === true) polled = true;
    place();
    if (viewportTimer !== null) clearTimeout(viewportTimer);
    viewportTimer = setTimeout(function () {
      viewportTimer = null;
      var vv = window.visualViewport, t = active && termOf(active);
      var s = 'inner=' + window.innerWidth + 'x' + window.innerHeight +
        (vv ? ',vv=' + Math.round(vv.width) + 'x' + Math.round(vv.height) +
          '@' + Math.round(vv.offsetTop) + ',scale=' + vv.scale.toFixed(2) : '') +
        ',bar=' + bar.style.bottom + ',term=' + (geom.height || 'full') +
        (geom.top ? '@' + geom.top : '') + (t ? ',size=' + t.cols + 'x' + t.rows : '') +
        (polled ? ',by=poll' : '');
      polled = false;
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

    tabs.push({n: 1, frame: null, marked: false, closed: false, geom: '/'});
    active = tabs[0];
    watch(tabs[0]);
    render();

    window.addEventListener('resize', onViewport);
    if (window.visualViewport) {
      window.visualViewport.addEventListener('resize', onViewport);
      window.visualViewport.addEventListener('scroll', onViewport);
    }
    onViewport();
    setInterval(function () {
      if (viewportKey() !== seenViewport) onViewport(true);
    }, POLL_INTERVAL);
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', init);
  } else {
    init();
  }

  // dragScroll makes a vertical drag with one finger or the pen on this
  // page's terminal scroll it: each row the touch moves is a synthetic
  // wheel event, which xterm handles like a real one. So a drag scrolls
  // the scrollback in a shell, sends wheel reports to a program that asked
  // for mouse events (vim with 'mouse' set, mc), and arrow keys to other
  // full-screen programs (less). The browser doesn't pan the page then,
  // and xterm's own touch scrolling is kept out. Taps are left alone, so
  // they still click. While the page is zoomed in, the browser pans.
  function dragScroll() {
    var drag = null; // {x, y, lastY, acc, unit, t, screen}
    var reported = false, pointer = 'none'; // the last pointerdown's pointerType

    function wheelReports(t) {
      var m = t.modes && t.modes.mouseTrackingMode;
      return m === 'vt200' || m === 'drag' || m === 'any';
    }

    function wheel(dir) {
      var ev;
      try {
        // deltaMode 1: lines. A positive deltaY scrolls down.
        ev = new WheelEvent('wheel', {deltaY: dir, deltaMode: 1, clientX: drag.x, clientY: drag.y,
          bubbles: true, cancelable: true});
      } catch (e) {
        return;
      }
      drag.screen.dispatchEvent(ev);
    }

    window.addEventListener('pointerdown', function (e) {
      pointer = e.pointerType || 'none';
    }, true);

    window.addEventListener('touchstart', function (e) {
      drag = null;
      var t = window.term;
      if (e.touches.length !== 1 || !t || !t.element || !t.element.contains(e.target)) return;
      var vv = window.top.visualViewport;
      if (vv && Math.abs(vv.scale - 1) >= 0.01) return;
      var p = e.touches[0];
      drag = {x: p.clientX, y: p.clientY, lastY: p.clientY, acc: 0, unit: 0, t: t, screen: null};
    }, true);

    window.addEventListener('touchmove', function (e) {
      if (!drag) return;
      var p = e.touches[0];
      if (e.touches.length !== 1) {
        drag = null;
        return;
      }
      if (!drag.unit) {
        // The first move decides: a vertical drag is ours, a horizontal one
        // the browser's.
        if (Math.abs(p.clientY - drag.y) < Math.abs(p.clientX - drag.x)) {
          drag = null;
          return;
        }
        var screen = drag.t.element.querySelector('.xterm-screen');
        var rowHeight = screen ? screen.getBoundingClientRect().height / drag.t.rows : 0;
        if (!(rowHeight > 0)) {
          drag = null;
          return;
        }
        drag.screen = screen;
        drag.unit = rowHeight * (wheelReports(drag.t) ? WHEEL_ROWS : 1);
        if (!reported) {
          // Once per page: how the device delivers a drag.
          reported = true;
          report('drag', 'first,pointer=' + pointer + ',mouse=' +
            (drag.t.modes ? drag.t.modes.mouseTrackingMode : '?') + ',buffer=' + drag.t.buffer.active.type);
        }
      }
      if (e.cancelable) e.preventDefault();
      e.stopPropagation();
      // Moving up shows what is below: scroll down.
      drag.acc += drag.lastY - p.clientY;
      drag.lastY = p.clientY;
      while (Math.abs(drag.acc) >= drag.unit) {
        var dir = drag.acc > 0 ? 1 : -1;
        drag.acc -= dir * drag.unit;
        wheel(dir);
      }
    }, {capture: true, passive: false});

    var end = function () { drag = null; };
    window.addEventListener('touchend', end, true);
    window.addEventListener('touchcancel', end, true);
  }

  // deferFirstFocus makes the first focus() of this page's terminal wait
  // until FOCUS_EARLIEST ms after the page started loading, and drops it
  // if the tab is hidden by then. ttyd's page makes that call itself when
  // its WebSocket opens; later calls, such as the bar's when a tab is
  // shown, are left alone. window.term gets an accessor before ttyd's
  // script runs, so the terminal can be caught when the page assigns it.
  //
  // On the device, a reload with the keyboard open kept the keyboard: the
  // new page started with the visual viewport shrunk and nothing focused,
  // but the keyboard wasn't drawn. Neither a focus nor a blur from the new
  // page changed it, nor a blur on pagehide: only taps did. A blur on a
  // live page closes the keyboard (the bar's tab switch does it), so the
  // terminal gives up the focus on beforeunload, when a reload starts. On
  // the device that didn't help either, but it is harmless. (If ttyd's
  // "Leave site?" dialog is on and the user stays, the terminal stays
  // unfocused until tapped; serve.sh turns the dialog off.)
  //
  // Reports: focus/first (when, and the visual viewport then), then
  // focus/done or focus/skipped,hidden; focus/stale if the keyboard was up
  // with nothing focused anyway, with vk: whether the browser has the
  // VirtualKeyboard API, which could show and hide it.
  function deferFirstFocus() {
    var term;

    function viewport() {
      var vv = window.top.visualViewport;
      return vv ? Math.round(vv.width) + 'x' + Math.round(vv.height) + '@' + Math.round(vv.offsetTop) : 'none';
    }

    // shown reports whether this page's terminal is the active tab's. A
    // hidden tab must not take the focus: typing would go to a tab nobody
    // sees. Hidden tabs are frames without the class inktty-on, and tab 1,
    // the top page's own terminal, is covered when a frame has it.
    function shown() {
      try {
        if (window.top === window) return !document.querySelector('iframe.inktty-tab.inktty-on');
        var f = window.frameElement;
        return !f || /(^| )inktty-on( |$)/.test(f.className);
      } catch (e) {
        return true;
      }
    }

    // keyboardUp reports whether the visual viewport is shrunk, as by the
    // on-screen keyboard, while the page isn't zoomed.
    function keyboardUp() {
      var vv = window.visualViewport;
      return !!vv && Math.abs(vv.scale - 1) < 0.01 && vv.height < window.innerHeight - 100;
    }

    // stale reports a keyboard that is up while nothing in the top page has
    // the focus: one left over from the page before a reload.
    function stale() {
      var a = document.activeElement;
      return window.top === window && keyboardUp() &&
        (!a || a === document.body || a === document.documentElement);
    }

    function wrap(t) {
      var focus = t.focus;
      t.focus = function () {
        delete t.focus; // back to xterm's own
        var args = arguments;
        var at = Math.round(performance.now());
        var wait = FOCUS_EARLIEST - at;
        report('focus', 'first,at=' + at + 'ms,wait=' + Math.max(0, wait) + 'ms,vv=' + viewport());
        var go = function () {
          if (t.textarea && document.activeElement === t.textarea) return; // a tap came first
          if (!shown()) {
            report('focus', 'skipped,hidden');
            return;
          }
          if (stale()) report('focus', 'stale,vv=' + viewport() + ',vk=' + ('virtualKeyboard' in navigator));
          focus.apply(t, args);
          if (wait > 0) {
            report('focus', 'done,focused=' + (!!t.textarea && document.activeElement === t.textarea) +
              ',vv=' + viewport());
          }
        };
        if (wait > 0) {
          setTimeout(go, wait);
        } else {
          go();
        }
      };
    }

    try {
      Object.defineProperty(window, 'term', {
        configurable: true,
        enumerable: true,
        get: function () { return term; },
        set: function (t) {
          term = t;
          if (t && typeof t.focus === 'function' && !Object.prototype.hasOwnProperty.call(t, 'focus')) wrap(t);
        }
      });
    } catch (e) {
      // window.term stays a plain property, and the focus isn't deferred.
    }

    window.addEventListener('beforeunload', function () {
      if (term && typeof term.blur === 'function') term.blur();
    });
  }
})();
