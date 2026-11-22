package dom

// nativeReadablePageFunction pages the readable text. The walk is the same
// textWalk readReadableText uses, asked for offset+page+1 characters (the +1 is
// a sentinel proving more text exists), so any page is a slice of the one text
// an offset-0 read walks. total is known only when the walk reached the end of
// the readable root with no limit hit; otherwise it is null.
const nativeReadablePageFunction = `
function readReadablePage(offset){
  var PAGE=20000;
  state.cap=50000;
  if(state.visited>=state.cap){noteTruncation("node_visit_limit");return {text:"",offset:offset,next:null,total:null};}
  var full=textWalk(readableRoot(),offset+PAGE+1,state.cap,true),len=full.length;
  var start=Math.min(offset,len),end=Math.min(len,start+PAGE),c;
  if(start>0&&start<len){c=full.charCodeAt(start);if(c>=0xDC00&&c<=0xDFFF){start++;end=Math.min(len,start+PAGE);}}
  if(end<len){c=full.charCodeAt(end-1);if(c>=0xD800&&c<=0xDBFF)end--;}
  return {text:full.substring(start,end),offset:start,next:end<len?end:null,total:state.walkEnded?len:null};
}
`
