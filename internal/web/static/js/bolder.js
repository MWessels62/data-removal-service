// Bolder design: the Dashboard's mole game and the big Accept effect.
// Decoration only: nothing here sends, accepts or deletes anything. It acts
// only while the Design setting is Bolder, and keeps still under reduced
// motion.
(function () {
    'use strict';

    var root = document.documentElement;
    var calm = window.matchMedia('(prefers-reduced-motion: reduce)');
    function bolder() { return root.dataset.design === 'bolder'; }

    // A sponge swing and a burst of bubbles at (x, y) inside host, size z.
    function bonk(host, x, y, z) {
        if (calm.matches || !Element.prototype.animate) return;
        var s = document.createElement('span');
        s.className = 'spg';
        s.style.cssText = 'width:' + z + 'px;height:' + z + 'px;left:' + (x - z * 0.15) + 'px;top:' + (y - z * 0.65) + 'px';
        host.appendChild(s);
        s.animate([{ transform: 'rotate(20deg)' }, { transform: 'rotate(60deg)', opacity: 1, offset: 0.35 },
            { transform: 'rotate(-20deg)', opacity: 1, offset: 0.6 }, { transform: 'rotate(10deg)', opacity: 0 }],
        { duration: 560 }).onfinish = function () { s.remove(); };
        for (var i = 0; i < z / 8; i++) {
            var b = document.createElement('span'), d = 8 + Math.random() * z / 8;
            b.className = 'bb';
            b.style.cssText = 'width:' + d + 'px;height:' + d + 'px;left:' + x + 'px;top:' + y + 'px;opacity:0';
            host.appendChild(b);
            b.animate([{ opacity: 1 }, { transform: 'translate(' + (Math.random() - 0.5) * z * 2.4 + 'px,' + (-Math.random() * z * 1.3) + 'px)', opacity: 0 }],
                { delay: 320, duration: 700 + Math.random() * 600, easing: 'ease-out' }).onfinish = (function (el) { return function () { el.remove(); }; })(b);
        }
    }

    // The Dashboard banner: moles pop up and down; bonk one to knock it down.
    function game(banner) {
        var holes = Array.prototype.slice.call(banner.querySelectorAll('.hl'));
        var seen = true;
        if ('IntersectionObserver' in window) {
            new IntersectionObserver(function (e) { seen = e[0].isIntersecting; }).observe(banner);
        }
        holes.forEach(function (h) {
            h.addEventListener('click', function () {
                if (calm.matches) { h.classList.toggle('up'); return; }
                var a = banner.getBoundingClientRect(), r = h.getBoundingClientRect();
                bonk(banner, r.left - a.left + r.width / 2, r.top - a.top + r.height * 0.35, 90);
                if (!h.classList.contains('up')) return;
                setTimeout(function () {
                    h.classList.add('hit');
                    setTimeout(function () { h.classList.remove('up', 'hit'); }, 250);
                }, 300);
            });
        });
        // Runs only while Bolder is on, the banner is on screen and the tab is
        // in front; never under reduced motion.
        setInterval(function () {
            if (!bolder() || calm.matches || !seen || document.hidden || !banner.offsetParent) return;
            // A phone shows fewer holes; move only the ones on show.
            var shown = holes.filter(function (h) { return h.offsetParent; });
            var up = shown.filter(function (h) { return h.classList.contains('up'); });
            var down = shown.filter(function (h) { return !h.classList.contains('up'); });
            if (down.length && up.length < Math.ceil(shown.length / 2)) down[Math.random() * down.length | 0].classList.add('up');
            else if (up.length) up[Math.random() * up.length | 0].classList.remove('up');
        }, 1300);
    }

    // Accepting a confirmed reply from the Pipeline list: once the server has
    // said yes, a big sponge, bubbles, a short shake and the broker's name.
    // The row's own swap (app.js, moles.css) still does the real work.
    document.addEventListener('htmx:afterRequest', function (e) {
        var elt = e.detail && e.detail.elt;
        if (!bolder() || calm.matches || !e.detail.successful || !elt || !elt.matches('[data-mole-swap]')) return;
        var row = elt.closest('article'), spot = row && row.querySelector('.mole-spot-win');
        if (!spot) return;
        var m = spot.getBoundingClientRect();
        bonk(document.body, m.left + window.scrollX + m.width / 2, m.top + window.scrollY + 20, window.innerWidth < 640 ? 120 : 210);
        var main = document.querySelector('main');
        if (main) { main.classList.remove('shk'); void main.offsetWidth; main.classList.add('shk'); }
        var link = row.querySelector('.pipeline-result-title a');
        if (!link) return;
        // The toast already announces the result, so this pill is for the eye.
        var g = document.createElement('div');
        g.className = 'gone';
        g.setAttribute('aria-hidden', 'true');
        g.textContent = link.textContent.trim() + ': expunged';
        setTimeout(function () {
            document.body.appendChild(g);
            setTimeout(function () { g.remove(); }, 2200);
        }, 500);
    });

    document.addEventListener('DOMContentLoaded', function () {
        var banner = document.querySelector('[data-bonk]');
        if (banner) game(banner);
    });
})();
