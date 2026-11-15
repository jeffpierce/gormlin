package main

const auditStartScript = `(function(){
var key=%s;
if(!window.axe || window.axe.version!=="4.13.0" || typeof window.axe.run!=="function") return "invalid_axe";
var engine=window.axe;
var slot={status:"running",version:window.axe.version,result:null,document:document};
window[key]=slot;
var closed=false;
var closeEngine=function(){if(closed)return;
try{engine.frameMessenger({open:function(){return function(){}},post:function(){}});closed=true}
finally{if(window.axe===engine){if(previousAxeDescriptor)Object.defineProperty(window,"axe",previousAxeDescriptor);else delete window.axe}}};
slot.dispose=function(){if(slot.disposed)return;slot.disposed=true;clearTimeout(slot.timer);closeEngine();if(window[key]===slot)delete window[key];slot.result=null};
slot.timer=setTimeout(slot.dispose,25000);
var clipped=false;
var trim=function(v,n){var s=String(v==null?"":v);if(s.length>n)clipped=true;return s.slice(0,n)};
var nodes=function(items){return (items||[]).slice(0,2).map(function(n){if((n.target||[]).length>2)clipped=true;return {html:trim(n.html,200),target:(n.target||[]).slice(0,2).map(function(t){return trim(t,200)}),failure_summary:trim(n.failureSummary,300)}})};
var findings=function(items){return (items||[]).slice(0,10).map(function(f){return {id:trim(f.id,100),impact:trim(f.impact,40),description:trim(f.description,240),help:trim(f.help,240),help_url:trim(f.helpUrl,400),nodes:nodes(f.nodes),node_count:(f.nodes||[]).length}})};
try {engine.run(document,{iframes:false,resultTypes:["violations","incomplete"]}).then(function(r){
closeEngine();if(slot.disposed)return;
var v=r.violations||[],i=r.incomplete||[];
slot.result={url:trim(location.href,4096),title:trim(document.title,512),violations:findings(v),incomplete:findings(i),violation_count:v.length,incomplete_count:i.length,truncated:clipped||v.length>10||i.length>10||v.some(function(x){return x.nodes.length>2})||i.some(function(x){return x.nodes.length>2})};
slot.status="done";
},function(e){closeEngine();if(slot.disposed)return;slot.status="failed:"+trim(e&&e.message,120)});
} catch(e){closeEngine();slot.status="failed:"+trim(e&&e.message,120)}
return slot.version;
})()`

const auditPollScript = `(function(){var slot=window[%s];var result=JSON.stringify(slot?{status:slot.document===document?slot.status:"replaced",version:slot.version,result:slot.result}:{status:"missing"});if(slot&&slot.status!=="running")slot.dispose();return result;})()`

const auditCleanupScript = `(function(){var slot=window[%s];if(slot&&typeof slot.dispose==="function")slot.dispose();return "released";})()`
