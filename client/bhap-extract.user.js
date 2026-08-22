// ==UserScript==
// @name         Bastion bhap 本地 Go 隧道
// @namespace    bastion-extract
// @version      1.6
// @description  从当前 HTTPS 堡垒机的 /client/protocol/get 捕获启动参数，并显式交给本机 Go 隧道
// @match        https://*/*
// @run-at       document-start
// @grant        none
// ==/UserScript==

(function () {
    'use strict';

    var TARGET_PATH = '/client/protocol/get';
    // 可在页面控制台设置：localStorage.setItem('bhapDaemonURL', 'http://192.0.2.10:61212')
    // 删除该键可恢复为同机 daemon：localStorage.removeItem('bhapDaemonURL')。
    var DAEMON_URL = String(localStorage.getItem('bhapDaemonURL') || 'http://127.0.0.1:61212').replace(/\/+$/, '');
    var LOCAL_API = DAEMON_URL + '/session';
    var LOCAL_STATUS = DAEMON_URL + '/status';
    var PAGE_DOMAIN = location.origin;
    var currentKey = '';
    var notice = null;
    var liveLogs = null;
    var pendingCapture = null;

    function isTargetRequest(method, url) {
        if (String(method || '').toUpperCase() !== 'POST') return false;
        try { return new URL(String(url), location.href).pathname === TARGET_PATH; }
        catch (e) { return String(url || '').split('?')[0].endsWith(TARGET_PATH); }
    }

    function decodePayload(value) {
        var input = String(value || '').trim().replace(/\s/g, '')
            .replace(/-/g, '+').replace(/_/g, '/');
        input += '='.repeat((4 - input.length % 4) % 4);
        var binary = atob(input);
        var bytes = new Uint8Array(binary.length);
        for (var i = 0; i < binary.length; i++) bytes[i] = binary.charCodeAt(i);
        return JSON.parse(new TextDecoder('utf-8', { fatal: true }).decode(bytes));
    }

    function normalizeDomain(value) {
        try {
            var parsed = new URL(String(value || ''), PAGE_DOMAIN);
            if (parsed.protocol === 'https:' && parsed.origin === PAGE_DOMAIN) return parsed.origin;
        } catch (e) {}
        return PAGE_DOMAIN;
    }

    function captureFromResponse(response) {
        var payload = response && response.data;
        if (typeof payload !== 'string' || !payload) return;
        try {
            var json = decodePayload(payload);
            var extra = String(json.extra_url || '');
            try { extra = decodeURIComponent(extra); } catch (e) {}
            var token = (extra.match(/[?&]token=([0-9a-fA-F-]{8,})/) || [, ''])[1];
            var bhwsid = String(json.sid_value || '');
            if (!token || !bhwsid) throw new Error('启动 payload 缺少 token 或 BHWSID');
            show({
                token: token,
                bhwsid: bhwsid,
                domain: normalizeDomain(json.domain),
                serverAddresses: Array.isArray(json.server_addresses) ? json.server_addresses : []
            });
        } catch (e) {
            console.warn('[bhap] /client/protocol/get 响应解码失败:', e.message);
        }
    }

    function copyFallback(text) {
        if (!document.body) return false;
        var area = document.createElement('textarea');
        area.value = text;
        area.setAttribute('readonly', '');
        area.style.cssText = 'position:fixed;left:-9999px;top:0;opacity:0';
        document.body.appendChild(area);
        area.select();
        var copied = false;
        try { copied = document.execCommand('copy'); } catch (e) {}
        area.remove();
        return copied;
    }

    function copyCommand(command) {
        if (navigator.clipboard && navigator.clipboard.writeText) {
            navigator.clipboard.writeText(command).catch(function () { copyFallback(command); });
        } else {
            copyFallback(command);
        }
    }

    function closeLiveLogs() {
        if (liveLogs) {
            liveLogs.close();
            liveLogs = null;
        }
    }

    function styleButton(button, kind) {
        var styles = {
            primary: 'background:#157a37;color:#fff;border:2px solid #8dffae;',
            secondary: 'background:#103b24;color:#f2fff5;border:2px solid #65e88f;',
            danger: 'background:#b42318;color:#fff;border:2px solid #ff9b94;'
        };
        button.style.cssText = styles[kind] +
            'font:700 13px/1.2 -apple-system,BlinkMacSystemFont,"Segoe UI",sans-serif;' +
            'padding:7px 11px;border-radius:5px;cursor:pointer;letter-spacing:.1px;' +
            'text-shadow:none;box-shadow:0 1px 0 rgba(255,255,255,.15) inset;';
        button.onfocus = function () { button.style.outline = '3px solid #fff'; button.style.outlineOffset = '2px'; };
        button.onblur = function () { button.style.outline = ''; button.style.outlineOffset = ''; };
    }

    function refreshRequired(status, button) {
        status.textContent = '堡垒机 session 可能已失效：请重新在网页发起连接，抓到新 bhap 后再次点击“启动本地 Go 隧道”。';
        if (button) {
            button.disabled = false;
            button.textContent = '用新 session 重新启动';
            styleButton(button, 'danger');
        }
    }

    function startLiveLogs(panel, status, button) {
        closeLiveLogs();
        panel.textContent = '';
        liveLogs = new EventSource(DAEMON_URL + '/logs/stream');
        liveLogs.onmessage = function (event) {
            try {
                var entry = JSON.parse(event.data);
                var row = document.createElement('div');
                var stamp = entry.time ? new Date(entry.time).toLocaleTimeString() + ' ' : '';
                row.textContent = stamp + '[' + String(entry.level || 'info').toUpperCase() + '][' + (entry.component || 'daemon') + '] ' + String(entry.message || '').slice(0, 600);
                row.style.color = entry.level === 'error' ? '#ffaaa3' : entry.level === 'warn' ? '#ffe08a' : '#d8ffe2';
                if (entry.component === 'tunnel' && String(entry.message || '').indexOf('session refresh required') >= 0) {
                    refreshRequired(status, button);
                }
                var pinned = panel.scrollTop + panel.clientHeight >= panel.scrollHeight - 16;
                panel.appendChild(row);
                while (panel.childNodes.length > 300) panel.removeChild(panel.firstChild);
                if (pinned) panel.scrollTop = panel.scrollHeight;
            } catch (e) {}
        };
        liveLogs.onerror = function () {
            if (liveLogs && liveLogs.readyState === EventSource.CONNECTING) status.textContent = '日志连接中断，正在重连…';
        };
        fetch(LOCAL_STATUS, { mode: 'cors' }).then(function (response) {
            return response.ok ? response.json() : null;
        }).then(function (state) {
            if (state && state.state === 'refresh_required') refreshRequired(status, button);
        }).catch(function () {});
    }

    function line(parent, text, color) {
        var el = document.createElement('div');
        if (color) el.style.color = color;
        el.textContent = text;
        parent.appendChild(el);
        return el;
    }

    async function startLocalTunnel(capture, button, status, logPanel) {
        button.disabled = true;
        status.textContent = '正在将本次连接交给本机 Go 隧道…';
        try {
            var response = await fetch(LOCAL_API, {
                method: 'POST',
                mode: 'cors',
                headers: {
                    'Content-Type': 'application/json'
                },
                body: JSON.stringify({
                    token: capture.token,
                    bhwsid: capture.bhwsid,
                    domain: capture.domain,
                    server_addresses: capture.serverAddresses
                })
            });
            var body = await response.json().catch(function () { return {}; });
            if (!response.ok || body.status !== 'ready') throw new Error(body.error || '本机服务返回 HTTP ' + response.status);
            status.textContent = '本地隧道已就绪：' + body.listen + '\nssh -p ' + body.listen.split(':').pop() + ' root@127.0.0.1';
            startLiveLogs(logPanel, status, button);
        } catch (e) {
            status.textContent = '启动失败：' + e.message + '。确认 bhtunneld 正在运行。';
            button.disabled = false;
        }
    }

    function render(capture) {
        if (!document.body) {
            pendingCapture = capture;
            document.addEventListener('DOMContentLoaded', function onReady() {
                document.removeEventListener('DOMContentLoaded', onReady);
                if (pendingCapture) render(pendingCapture);
            });
            return;
        }
        if (notice) notice.remove();
        closeLiveLogs();

        var command = 'python3 bastion_client.py get-param ' + capture.token + ' ' + capture.bhwsid + ' ' + capture.domain;
        notice = document.createElement('div');
        notice.style.cssText = 'position:fixed;top:12px;right:12px;z-index:2147483647;' +
            'background:#1e1e1e;color:#e8ffe8;font:12px/1.45 Menlo,Monaco,monospace;' +
            'border:2px solid #37c871;border-radius:6px;padding:12px;max-width:min(500px,calc(100vw - 24px));' +
            'box-shadow:0 4px 20px rgba(0,0,0,.5);white-space:pre-wrap;word-break:break-all';
        var title = document.createElement('strong');
        title.textContent = 'bhap 已抓到 ✓';
        title.style.color = '#65e88f';
        notice.appendChild(title);
        line(notice, '');
        line(notice, 'token:  ' + capture.token);
        line(notice, 'BHWSID: ' + capture.bhwsid);
        line(notice, '');
        line(notice, '备用终端命令（已尝试复制）:', '#9cf');
        line(notice, command);
        line(notice, '');
        line(notice, '本次连接将发送至本机或已配置的可信网络 Go 服务。', '#ffd27a');
        line(notice, 'daemon: ' + DAEMON_URL, '#9cf');

        var controls = document.createElement('div');
        controls.style.cssText = 'margin-top:5px;display:flex;gap:8px;flex-wrap:wrap';
        var copy = document.createElement('button');
        copy.type = 'button';
        copy.textContent = '复制备用命令';
        styleButton(copy, 'secondary');
        copy.onclick = function (event) { event.stopPropagation(); copyCommand(command); };
        var launch = document.createElement('button');
        launch.type = 'button';
        launch.textContent = '启动本地 Go 隧道';
        styleButton(launch, 'primary');
        var close = document.createElement('button');
        close.type = 'button';
        close.textContent = '关闭';
        styleButton(close, 'danger');
        close.onclick = function (event) { event.stopPropagation(); closeLiveLogs(); notice.remove(); notice = null; };
        controls.append(copy, launch, close);
        notice.appendChild(controls);
        var status = line(notice, '', '#b9f8cc');
        var logPanel = document.createElement('div');
        logPanel.style.cssText = 'display:none;margin-top:9px;padding:7px;background:#07140c;border:1px solid #3c8054;' +
            'color:#d8ffe2;max-height:210px;overflow-y:auto;white-space:pre-wrap;word-break:break-word;' +
            'font:11px/1.45 Menlo,Monaco,monospace;text-shadow:none';
        notice.appendChild(logPanel);
        launch.onclick = function (event) {
            event.stopPropagation();
            logPanel.style.display = 'block';
            startLocalTunnel(capture, launch, status, logPanel);
        };
        document.body.appendChild(notice);
        copyCommand(command);
    }

    function show(capture) {
        var key = capture.token + '\n' + capture.bhwsid;
        if (key === currentKey) return;
        currentKey = key;
        console.info('[bhap] 已从 POST ' + TARGET_PATH + ' 捕获启动参数');
        render(capture);
    }

    // 该门户使用 jQuery/XHR：仅处理 POST /client/protocol/get 的响应。
    var nativeOpen = XMLHttpRequest.prototype.open;
    var nativeSend = XMLHttpRequest.prototype.send;
    XMLHttpRequest.prototype.open = function (method, url) {
        this.__bhapIsTarget = isTargetRequest(method, url);
        return nativeOpen.apply(this, arguments);
    };
    XMLHttpRequest.prototype.send = function () {
        var xhr = this;
        if (xhr.__bhapIsTarget) {
            xhr.addEventListener('load', function () {
                try {
                    if (xhr.responseType === 'json') captureFromResponse(xhr.response);
                    else captureFromResponse(JSON.parse(xhr.responseText));
                } catch (e) {
                    console.warn('[bhap] 无法读取 /client/protocol/get 响应:', e.message);
                }
            }, { once: true });
        }
        return nativeSend.apply(this, arguments);
    };

    console.info('[bhap] 抓取脚本 v1.6 已加载：仅监听当前 HTTPS 页面上的 POST ' + TARGET_PATH);
})();
