package SCRP

// pfHookJS — fetch/XHR-перехваток для вкладок монитора (дамп тел запросов/ответов)
// и pfOneLine — однострочник для логов. Перенесённый из cmd/pluginsetup эталонный
// путь подписи (SIGN_ONLY/PLUGIN_SIGN, pfSignFlow) удалён 27.12.2026: монитор
// подписывает сам (причина прежних зависаний — скрытая вкладка, см. keepTabActive),
// эталонный прогон остаётся отдельным инструментом cmd/pluginsetup.

import "strings"

const pfHookJS = `(function(){
	window.__errs = window.__errs || [];
	window.__plugin = window.__plugin || [];
	function push(arr, s){ if(arr.length<200) arr.push(s); }
	function fmt(a){
		if (typeof a==='string') return a;
		if (a instanceof Error) return a.name+': '+(a.message||'')+' | '+String(a.stack||'').replace(/\s+/g,' ').slice(0,300);
		try { var j=JSON.stringify(a); if(j==='{}'&&a&&a.fault){ return 'fault='+JSON.stringify(a.fault).slice(0,600); } return j; } catch(e){ return String(a); }
	}
	['error','warn'].forEach(function(lvl){
		var orig = console[lvl];
		console[lvl] = function(){
			var parts=[]; for(var i=0;i<arguments.length;i++){ parts.push(fmt(arguments[i])); }
			push(window.__errs, lvl.toUpperCase()+': '+parts.join(' ').slice(0,400));
			return orig && orig.apply(console, arguments);
		};
	});
	window.addEventListener('error', function(e){ push(window.__errs, 'WINDOW_ERROR: '+(e.message||'')+' @'+(e.filename||'').slice(0,90)); });
	window.addEventListener('unhandledrejection', function(e){
		var r=e.reason; var t='';
		try { t = fmt(r); } catch(err){ t=String(r); }
		push(window.__errs, 'REJECTION: '+String(t).slice(0,900));
	});
	var XO = XMLHttpRequest.prototype.open;
	var XS = XMLHttpRequest.prototype.send;
	XMLHttpRequest.prototype.open = function(m, u){ this.__u = String(u); this.__m = m; return XO.apply(this, arguments); };
	XMLHttpRequest.prototype.send = function(){
		var x = this; var low = (x.__u||'').toLowerCase();
		var want = low.indexOf('sign')!==-1||low.indexOf('crypt')!==-1||low.indexOf('poa')!==-1||
		             low.indexOf('deed')!==-1||low.indexOf('cert')!==-1||low.indexOf('trust')!==-1;
		if (want) { x.addEventListener('loadend', function(){
			var body=''; try { body = (typeof x.response==='string'? x.response : JSON.stringify(x.response)) || ''; } catch(e){ body='[нечитаемый ответ]'; }
			push(window.__plugin, 'XHR '+x.__m+' '+x.status+' '+(x.__u||'').slice(0,150)+' :: '+String(body).slice(0,700));
		}); }
		return XS.apply(this, arguments);
	};
	var opm = window.postMessage.bind(window);
	window.postMessage = function(){
		try { var m = arguments[0]; var s = (typeof m==='string')? m : JSON.stringify(m);
			if (s && s.indexOf('lugin')!==-1) push(window.__plugin, 'PM_OUT '+s.slice(0,900)); } catch(e){}
		return opm.apply(window, arguments);
	};
	window.addEventListener('message', function(ev){
		try { var d = ev.data; if(!d) return;
			var s = (typeof d==='string')? d : JSON.stringify(d);
			if (s && s.indexOf('lugin')!==-1) push(window.__plugin, 'PM_IN '+s.slice(0,900)); } catch(e){}
	}, true);
	return 'hooked';
})()`

// pfProbeJS — 4 запроса криптопровайдерами через content script плагина.

func pfOneLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > max {
		return s[:max] + "…"
	}
	return s
}
