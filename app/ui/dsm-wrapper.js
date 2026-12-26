/*
 * DSM 7 native floating-window registration.
 *
 * INFO.dsmappname points to the AppInstance class below. A plain ".url" entry
 * makes DSM open a browser page/tab; a type:"app" class extending
 * SYNO.SDS.AppInstance gives the package an in-DSM resizable window whose
 * content is our same-origin management page in an iframe.
 */
Ext.ns('com.dsmssrust.ShadowsocksRust');

Ext.define('com.dsmssrust.ShadowsocksRust.AppInstance', {
    extend: 'SYNO.SDS.AppInstance',
    appWindowName: 'com.dsmssrust.ShadowsocksRust.AppWindow',
    constructor: function () {
        this.callParent(arguments);
    }
});

Ext.define('com.dsmssrust.ShadowsocksRust.AppWindow', {
    extend: 'SYNO.SDS.AppWindow',
    constructor: function (config) {
        var cacheKey = 'v=' + encodeURIComponent('__APP_VERSION__') + '&t=' + new Date().getTime();
        var defaults = {
            resizable: true,
            maximizable: true,
            minimizable: true,
            width: 1200,
            height: 780,
            minWidth: 760,
            minHeight: 560,
            layout: 'fit',
            border: false,
            cls: 'syno-app-shadowsocksrust-wrapper',
            items: [
                {
                    xtype: 'box',
                    autoEl: {
                        tag: 'iframe',
                        src: '/webman/3rdparty/ShadowsocksRust/index.html?' + cacheKey,
                        frameborder: '0',
                        style: 'width:100%; height:100%; border:none; display:block;'
                    }
                }
            ]
        };
        this.callParent([Ext.apply(defaults, config)]);
        if (window.SYNO && window.SYNO.SDS) {
            window.SYNO.SDS.ShadowsocksRustWindow = this;
        }
    },
    raiseWindow: function () {
        var mgr = (window.SYNO && window.SYNO.SDS && window.SYNO.SDS.WindowMgr && window.SYNO.SDS.WindowMgr.bringToFront)
            ? window.SYNO.SDS.WindowMgr
            : this.manager;
        if (mgr && mgr.bringToFront) {
            mgr.bringToFront(this);
        }
        var maxZ = 0;
        var nodes = document.querySelectorAll('.x-window, .syno-app-win');
        for (var i = 0; i < nodes.length; i++) {
            var z = parseInt(window.getComputedStyle(nodes[i]).zIndex, 10);
            if (z > maxZ) {
                maxZ = z;
            }
        }
        if (this.setZIndex) {
            this.setZIndex(maxZ + 10);
        } else if (this.el) {
            this.el.setStyle('z-index', String(maxZ + 10));
        }
        if (mgr && mgr.getActive && mgr.getActive() !== this && this.setActive) {
            this.setActive(true);
        }
    },
    onOpen: function (info) {
        this.callParent([info]);
    },
    onRequest: function (info) {
        this.onOpen(info);
    }
});
