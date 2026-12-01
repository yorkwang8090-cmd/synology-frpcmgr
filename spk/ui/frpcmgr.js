/* DSM 7.2+ / 7.4 native desktop popup window hosting frpcmgr UI via authenticated CGI. */
SYNO.namespace("SYNO.SDS.FRPCMGR");

SYNO.SDS.FRPCMGR.Instance = Vue.extend({
    template:
        '<v-app-instance class-name="SYNO.SDS.FRPCMGR.Instance">' +
        '<v-app-window ref="appWindow" syno-id="SYNO.SDS.FRPCMGR.Window"' +
        ' width="1080" height="700" :resizable="true">' +
        '<iframe ref="frame" :src="src" title="FRP 管理器" allow="clipboard-write"' +
        ' style="display:block;width:100%;height:100%;border:0;background:#f3f5f8"></iframe>' +
        '</v-app-window>' +
        '</v-app-instance>',
    data: function () {
        return {
            src: "webman/3rdparty/frpcmgr/web/index.html?_t=" + Date.now(),
        };
    },
});
