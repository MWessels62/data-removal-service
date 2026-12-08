// Mole concept design: swaps in the concept's own moles, and runs the lawn
// game on the Dashboard. Decoration only: nothing here sends, accepts or
// deletes anything. The game acts only while the Design setting is Mole
// concept, and keeps still under reduced motion.
(function () {
    'use strict';

    var root = document.documentElement;
    var calm = window.matchMedia('(prefers-reduced-motion: reduce)');
    var LILAC = '/static/img/moles.svg#', OWN = '/static/img/concept-moles.svg#';
    function concept() { return root.dataset.design === 'concept'; }

    // Every mole picture in the page, in this design's drawing.
    function dress() {
        var from = concept() ? LILAC : OWN, to = concept() ? OWN : LILAC;
        document.querySelectorAll('use').forEach(function (u) {
            var href = u.getAttribute('href') || '';
            if (href.indexOf(from) === 0) u.setAttribute('href', to + href.slice(from.length));
        });
    }

    function wait(ms) { return new Promise(function (r) { setTimeout(r, ms); }); }
    function pick(a) { return a[Math.random() * a.length | 0]; }

    function lawnGame(host) {
        var lawn = host.querySelector('.lawn'), mal = host.querySelector('.mal'), talk = host.querySelector('.talk');
        var said = host.querySelector('.lawn-said'), go = host.querySelector('.lawn-go');
        var data = [['email', 'old email'], ['phone', 'work phone'], ['birthday', 'age guess'], ['address', 'last address'],
            ['full name', 'nickname'], ['job title', 'pay guess'], ['location', 'home town'], ['shopping', 'wish list']];
        var disguises = [['lm-d-glasses', 'Same data, new moustache'], ['lm-d-hat', 'Same data, new hat'], ['lm-d-wig', 'Same data, new hair']];
        var holes = Array.prototype.map.call(host.querySelectorAll('.hole'), function (el, i) {
            return { el: el, i: i, up: el.classList.contains('up'), n: i === 5 ? 1 : 0, busy: false, t: Date.now() };
        });
        var hits = 0, back = 0, auto = false, quiet = false, seen = true;
        var lines = ['One down', 'Squeak', 'Gone, for now', 'Wiped', 'That tickled'];

        // say() shows a line; tell() also reads it out, for what you did.
        function say(text) { talk.textContent = text; }
        function tell(text) { say(text); said.textContent = text; }
        function live() { return holes.filter(function (h) { return h.el.offsetParent; }); }
        function tally() {
            host.querySelector('.lawn-hits').textContent = hits;
            host.querySelector('.lawn-back').textContent = back;
        }
        function pop(h, wear) {
            if (h.up || h.busy) return;
            h.up = true; h.t = Date.now();
            var again = h.n > 0, d = disguises[(h.n + h.i) % 3], label = data[h.i][again ? h.n % 2 : 0];
            h.el.querySelector('text').textContent = label;
            h.el.querySelector('.d').setAttribute('href', '#' + (wear || (again ? d[0] : 'lm-none')));
            h.el.classList.remove('hit', 'bloom');
            h.el.classList.add('up');
            h.el.setAttribute('aria-label', 'Hole ' + (h.i + 1) + ', ' + label + ' is up');
            if (again) { back++; if (!wear) say(d[1]); }
            tally();
        }
        function down(h) {
            h.up = false;
            h.el.classList.remove('up');
            // The name keeps the mole's word, which is still in the button.
            h.el.setAttribute('aria-label', 'Hole ' + (h.i + 1) + ', ' + h.el.querySelector('text').textContent + ' is down');
        }
        function suds(el) {
            if (calm.matches || !el.animate) return;
            for (var i = 0; i < 9; i++) {
                var b = document.createElement('span'), z = 8 + Math.random() * 16;
                b.className = 'bub';
                b.style.cssText = 'width:' + z + 'px;height:' + z + 'px;left:' + (35 + Math.random() * 30) + '%;top:45%';
                el.appendChild(b);
                b.animate([{ transform: 'scale(.2)', opacity: 1 }, { transform: 'translate(' + (Math.random() - 0.5) * 140 + 'px,' + (-30 - Math.random() * 90) + 'px)', opacity: 0 }],
                    { duration: 700 + Math.random() * 500, easing: 'ease-out' }).onfinish = (function (x) { return function () { x.remove(); }; })(b);
            }
        }
        function swing() {
            if (calm.matches || !mal.firstElementChild.animate) return;
            mal.firstElementChild.animate([{ transform: 'rotate(28deg)' }, { transform: 'rotate(50deg)', offset: 0.3 },
                { transform: 'rotate(-22deg)', offset: 0.6 }, { transform: 'rotate(28deg)' }], { duration: 280 });
        }
        async function hit(h, msg) {
            if (!h.up || h.busy) return;
            h.busy = true; hits++; tally();
            if (msg) tell(msg);
            await wait(calm.matches ? 0 : 110);
            h.el.classList.add('hit'); suds(h.el);
            await wait(190);
            h.n++; down(h);
            await wait(420);
            h.el.classList.remove('hit'); h.busy = false;
        }
        function aim(x, y, glide) {
            var k = mal.offsetWidth / 120;
            mal.classList.toggle('glide', !!glide);
            mal.style.left = x - 16 * k + 'px';
            mal.style.top = y - 76 * k + 'px';
            mal.classList.add('on');
        }
        async function aimAt(h) {
            var a = lawn.getBoundingClientRect(), r = h.el.getBoundingClientRect();
            aim(r.left - a.left + r.width / 2, r.top - a.top + r.height * 0.32, true);
            await wait(calm.matches ? 0 : 250);
        }

        lawn.addEventListener('pointermove', function (e) {
            if (auto || e.pointerType !== 'mouse') return;
            var a = lawn.getBoundingClientRect();
            aim(e.clientX - a.left, e.clientY - a.top);
        });
        lawn.addEventListener('pointerleave', function () { if (!auto) mal.classList.remove('on'); });
        holes.forEach(function (h) {
            h.el.addEventListener('click', function (e) {
                if (auto) return;
                quiet = false;
                if (e.pointerType !== 'mouse') {
                    aimAt(h);
                    setTimeout(function () { if (!auto) mal.classList.remove('on'); }, 700);
                }
                swing();
                if (h.up) hit(h, hits === 5 ? 'Tiring, isn’t it?' : lines[hits % 5]);
                else tell('Missed. They’re quick');
            });
        });

        // Runs only while this design is on, the lawn is on screen and the tab
        // is in front; never under reduced motion.
        setInterval(function () {
            if (!concept() || calm.matches || !seen || document.hidden || quiet) return;
            var up = live().filter(function (h) { return h.up; });
            if (up.length >= (auto ? 4 : 3)) {
                var oldest = up.sort(function (a, b) { return a.t - b.t; })[0];
                if (!auto && !oldest.busy && Date.now() - oldest.t > 2600) down(oldest);
            } else {
                var free = live().filter(function (h) { return !h.up && !h.busy; });
                if (free.length) pop(pick(free));
            }
        }, 820);

        function free() { return live().filter(function (h) { return h.up && !h.busy; }); }
        // "Let Expunge do it": the game plays itself. Nothing is sent.
        async function run() {
            if (auto) return;
            if (calm.matches) {
                live().forEach(function (h) { down(h); h.el.classList.add('bloom'); });
                tell('All quiet. Expunge keeps watching');
                return;
            }
            auto = true; quiet = false;
            go.textContent = 'Expunging';
            live().forEach(function (h) { h.el.classList.remove('bloom'); });
            tell('Put your feet up');
            for (var k = 0; k < 8; k++) {
                var up = free();
                if (!up.length) { pop(pick(live().filter(function (h) { return !h.busy; }))); await wait(380); up = free(); }
                if (!up.length) continue;
                var h = pick(up);
                await aimAt(h); swing(); hit(h); await wait(220);
            }
            quiet = true;
            for (var u = free()[0]; u; u = free()[0]) { await aimAt(u); swing(); hit(u); await wait(220); }
            await wait(750);
            mal.classList.remove('on');
            var all = live();
            for (var i = 0; i < all.length; i++) { all[i].el.classList.add('bloom'); await wait(70); }
            tell('All quiet. Expunge keeps watching');
            await wait(2600);
            var last = live()[live().length > 6 ? 5 : 2];
            if (last) {
                pop(last, 'lm-d-flower'); say('Hang on. That flower has teeth');
                await wait(1500);
                await aimAt(last); swing(); await hit(last, 'Nice try');
                last.el.classList.add('bloom');
                await wait(500);
            }
            mal.classList.remove('on');
            auto = false;
            go.textContent = 'Do that again';
        }
        go.addEventListener('click', run);

        if ('IntersectionObserver' in window) {
            new IntersectionObserver(function (e) { seen = e[0].isIntersecting; }).observe(lawn);
        }
    }

    document.addEventListener('DOMContentLoaded', function () {
        dress();
        var host = document.querySelector('[data-lawn]');
        if (host) lawnGame(host);
    });
    document.addEventListener('htmx:load', dress);
    new MutationObserver(dress).observe(root, { attributes: true, attributeFilter: ['data-design'] });
})();
