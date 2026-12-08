// Click, change and key handling for the whole UI, in place of inline
// onclick/onchange attributes, so the Content-Security-Policy can refuse
// inline event handlers. Templates mark elements with:
//   data-call="fn" [data-arg="x"]  run window.fn(x), or fn() with this = the element
//   data-toggle="id"               show/hide #id, keeping aria-expanded in step
//   data-hide="id"                 hide #id
//   data-autosubmit                submit the form when the value changes
// role="button" elements with data-call also answer Enter and Space.
(function () {
    'use strict';

    function call(el) {
        var fn = window[el.dataset.call];
        if (typeof fn !== 'function') return;
        var arg = el.dataset.arg;
        fn.apply(el, arg === undefined ? [] : [arg]);
    }

    document.addEventListener('click', function (e) {
        var el = e.target.closest('[data-call], [data-toggle], [data-hide]');
        if (!el || el.disabled) return;
        if (el.dataset.call) {
            call(el);
        } else if (el.dataset.toggle) {
            var t = document.getElementById(el.dataset.toggle);
            if (!t) return;
            var nowHidden = t.classList.toggle('hidden');
            if (el.hasAttribute('aria-expanded')) el.setAttribute('aria-expanded', String(!nowHidden));
        } else if (el.dataset.hide) {
            var h = document.getElementById(el.dataset.hide);
            if (h) h.classList.add('hidden');
        }
    });

    // Dropdown menus built on <details class="more-menu">: close after a
    // choice, on a click elsewhere, and on Escape.
    document.addEventListener('click', function (e) {
        document.querySelectorAll('details.more-menu[open]').forEach(function (d) {
            if (!d.contains(e.target) || e.target.closest('.more-menu-item')) d.open = false;
        });
    });
    document.addEventListener('keyup', function (e) {
        if (e.key !== 'Escape') return;
        document.querySelectorAll('details.more-menu[open]').forEach(function (d) { d.open = false; d.querySelector('summary').focus(); });
    });

    document.addEventListener('keydown', function (e) {
        if (e.key !== 'Enter' && e.key !== ' ') return;
        var el = e.target.closest('[role="button"][data-call]');
        if (!el || el !== e.target) return;
        e.preventDefault();
        call(el);
    });

    document.addEventListener('change', function (e) {
        if (e.target.matches('[data-autosubmit]') && e.target.form) e.target.form.submit();
        // The Design choice (Settings): applies at once, no reload.
        if (e.target.matches('input[name="design"]') && typeof window.setDesign === 'function') window.setDesign(e.target.value);
    });

    // Accepting a confirmed or no-data reply plays a short mole animation in
    // the mole designs, so htmx holds the row for it. Not in Current, and not
    // with reduced motion. Set on press, before htmx reads hx-swap.
    var calm = window.matchMedia('(prefers-reduced-motion: reduce)');
    document.addEventListener('click', function (e) {
        var b = e.target.closest('[data-mole-swap]');
        if (!b) return;
        var moles = document.documentElement.hasAttribute('data-moles') && !calm.matches;
        b.setAttribute('hx-swap', moles ? b.dataset.moleSwap : 'outerHTML');
    }, true);
})();
