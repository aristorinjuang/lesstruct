document.addEventListener('DOMContentLoaded', function () {
  var root = document.getElementById('reactions');
  if (!root) return;
  var slug = root.getAttribute('data-slug');
  var maxClaps = parseInt(root.getAttribute('data-max-claps'), 10);
  if (!(maxClaps > 0)) maxClaps = 20;
  var clapButtons = Array.prototype.slice.call(document.querySelectorAll('[data-reaction="clap"]'));
  var countSpans = Array.prototype.slice.call(document.querySelectorAll('[data-reaction-count]'));
  var readLaterButtons = Array.prototype.slice.call(document.querySelectorAll('[data-reaction="read-later"]'));
  var loginLinks = Array.prototype.slice.call(document.querySelectorAll('[data-reaction-login]'));
  var errorBoxes = Array.prototype.slice.call(document.querySelectorAll('[data-reaction-error]'));
  function hasHint() {
    try {
      return /(?:^|;\s*)lesstruct_auth=/.test(document.cookie);
    } catch (e) {
      return false;
    }
  }
  function showError(message) {
    if (!errorBoxes.length) return;
    errorBoxes.forEach(function (box) {
      box.textContent = message;
      box.style.display = 'block';
    });
  }
  function clearError() {
    if (!errorBoxes.length) return;
    errorBoxes.forEach(function (box) {
      box.textContent = '';
      box.style.display = 'none';
    });
  }
  function showLogin() {
    loginLinks.forEach(function (link) {
      link.style.display = 'block';
    });
  }
  function updateClap(count, viewerClaps) {
    countSpans.forEach(function (span) {
      span.hidden = count === 0;
      span.textContent = String(count);
    });
    clapButtons.forEach(function (btn) {
      if (viewerClaps >= maxClaps) {
        btn.disabled = true;
        var limit = root.getAttribute('data-label-limit');
        if (limit) btn.title = limit;
      }
    });
  }
  function updateReadLater(pressed) {
    if (!readLaterButtons.length) return;
    var addLabel = root.getAttribute('data-label-read-later');
    var removeLabel = root.getAttribute('data-label-remove-read-later');
    var label = pressed ? (removeLabel || addLabel || '') : (addLabel || '');
    readLaterButtons.forEach(function (btn) {
      btn.setAttribute('aria-pressed', pressed ? 'true' : 'false');
      if (label) {
        btn.setAttribute('aria-label', label);
        btn.title = label;
      }
      if (pressed) {
        btn.classList.add('is-active');
      } else {
        btn.classList.remove('is-active');
      }
    });
  }
  if (!hasHint()) {
    showLogin();
    return;
  }
  fetch('/api/v1/content_items/' + encodeURIComponent(slug) + '/reactions', {
    credentials: 'same-origin',
    headers: { Accept: 'application/json' }
  }).then(function (response) {
    if (response.status === 401) {
      showLogin();
      return null;
    }
    if (!response.ok) return null;
    return response.json();
  }).then(function (payload) {
    if (!payload || !payload.data) return;
    var data = payload.data;
    updateClap(data.claps, (data.viewer && data.viewer.claps) || 0);
    updateReadLater(!!(data.viewer && data.viewer.readLater));
    clapButtons.forEach(function (btn) {
      btn.disabled = false;
    });
    readLaterButtons.forEach(function (btn) {
      btn.disabled = false;
    });
    if (data.viewer && data.viewer.claps >= maxClaps) {
      clapButtons.forEach(function (btn) {
        btn.disabled = true;
      });
    }
  }).catch(function () {
    showError('Network error. Please try again.');
  });

  var pending = 0;
  var debounceTimer = null;
  var clapSeq = 0;
  var lastAppliedSeq = 0;
  function reducedMotion() {
    try {
      return window.matchMedia('(prefers-reduced-motion: reduce)').matches;
    } catch (e) {
      return true;
    }
  }
  function showBubble(button, n) {
    if (!button) return;
    var bubble = button.querySelector(':scope > .reactions-bubble');
    if (!bubble) {
      bubble = document.createElement('span');
      bubble.className = 'reactions-bubble';
      bubble.setAttribute('aria-hidden', 'true');
      button.appendChild(bubble);
    }
    bubble.textContent = '+' + n;
    bubble.style.display = 'inline';
    if (!reducedMotion()) {
      bubble.classList.remove('reactions-bubble-animate');
      void bubble.offsetWidth;
      bubble.classList.add('reactions-bubble-animate');
    }
  }
  function hideBubbles() {
    clapButtons.forEach(function (btn) {
      var bubble = btn.querySelector(':scope > .reactions-bubble');
      if (bubble) bubble.style.display = 'none';
    });
  }
  function flushClaps(useKeepalive) {
    if (pending <= 0) return;
    var count = pending;
    pending = 0;
    clapSeq += 1;
    var seq = clapSeq;
    hideBubbles();
    clearError();
    fetch('/api/v1/content_items/' + encodeURIComponent(slug) + '/claps', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ count: count }),
      keepalive: useKeepalive === true
    }).then(function (response) {
      if (!response.ok) {
        return response.text().then(function (text) {
          try {
            var parsed = JSON.parse(text);
            showError((parsed.error && parsed.error.message) || 'Failed to clap.');
          } catch (e) {
            showError('Failed to clap.');
          }
        });
      }
      return response.json().then(function (payload) {
        if (seq <= lastAppliedSeq) return;
        lastAppliedSeq = seq;
        if (!payload || !payload.data) return;
        updateClap(payload.data.claps, (payload.data.viewer && payload.data.viewer.claps) || 0);
      });
    }).catch(function () {
      showError('Network error. Please try again.');
    });
  }
  clapButtons.forEach(function (btn) {
    btn.addEventListener('click', function () {
      clearError();
      pending += 1;
      if (pending > 10) pending = 10;
      showBubble(btn, pending);
      if (debounceTimer) clearTimeout(debounceTimer);
      debounceTimer = setTimeout(function () { flushClaps(false); }, 400);
    });
  });
  window.addEventListener('pagehide', function () {
    if (debounceTimer) {
      clearTimeout(debounceTimer);
      debounceTimer = null;
    }
    flushClaps(true);
  });

  var readLaterBusy = false;
  readLaterButtons.forEach(function (btn) {
    btn.addEventListener('click', function () {
      if (readLaterBusy) return;
      readLaterBusy = true;
      clearError();
      var currently = btn.getAttribute('aria-pressed') === 'true';
      var next = !currently;
      updateReadLater(next);
      var method = next ? 'PUT' : 'DELETE';
      fetch('/api/v1/content_items/' + encodeURIComponent(slug) + '/read-later', {
        method: method,
        credentials: 'same-origin'
      }).then(function (response) {
        readLaterBusy = false;
        if (!response.ok) {
          updateReadLater(currently);
          return response.text().then(function (text) {
            try {
              var parsed = JSON.parse(text);
              showError((parsed.error && parsed.error.message) || 'Failed to update.');
            } catch (e) {
              showError('Failed to update.');
            }
          });
        }
        return response.json().then(function (payload) {
          if (!payload || !payload.data || !payload.data.viewer) return;
          updateReadLater(!!payload.data.viewer.readLater);
        });
      }).catch(function () {
        readLaterBusy = false;
        updateReadLater(currently);
        showError('Network error. Please try again.');
      });
    });
  });
});
