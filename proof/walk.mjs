import fs from 'node:fs';
import {execFileSync} from 'node:child_process';
import {chromium} from 'playwright-core';
import {startMockModel} from '../tools/witness/mock-model.mjs';
import {setupWalk,setupShown} from '../tools/witness/first-day.mjs';
import {HostLog,sentTo,committedTurnOf} from '../tools/witness/lib.mjs';
import {sendPrompt,untilTrue} from '../tools/witness/scenarios.mjs';
const [side,pid,port]=process.argv.slice(2),temp=process.env.RUNNER_TEMP;
const output=`${temp}/out/${side}`,mockLog=output+'-mock.jsonl',log=new HostLog(`${temp}/${side}`);
const bytes=()=>Number(execFileSync('python',['proof/iobytes.py',pid],{encoding:'utf8'}));
const mock=await startMockModel({logPath:mockLog});
const timer=setTimeout(()=>process.exit(1),210000);
let browser,page;
try {
 await untilTrue(()=>fs.existsSync(output+'-io.txt')&&fs.readFileSync(output+'-io.txt','utf8').includes('goal_read=2'),40000,'two lists');
 browser=await chromium.launch();page=await browser.newPage({viewport:{width:1440,height:900}});
 const shot=async label=>page.screenshot({path:output+'-'+label+'.png'});
 const ctx={page,mock,log,mockLog,shot};
 await page.goto(`http://127.0.0.1:${port}/`);
 await setupShown(page).waitFor({timeout:30000});await setupWalk(ctx);
 const calls=()=>fs.existsSync(mockLog)?fs.readFileSync(mockLog,'utf8').trim().split('\n').map(JSON.parse).filter(r=>r.kind==='chat'):[];
 let id,total=0,batch;
 for(let i=-1;i<=20;i++){
  const text=`witness goal bytes #${i}`;
  const mark=log.mark();const before=bytes();if(i===1)batch=before;
  await sendPrompt(ctx,text);
  let send;
  await untilTrue(()=>{const lines=log.after(mark);send=sentTo(lines);return lines.some(committedTurnOf(send))},30000,`committed turn ${i}`);
  const after=bytes(),delta=after-before;
  const call=calls().findLast(r=>r.prompt?.includes(text));
  if(!call||id&&send.conversationId!==id)throw Error('missing mock turn or conversation changed');
  id=send.conversationId;
  console.log(`send=${i} bytes=${delta} messages=${call.messages} committed=${id}`);
  if(i>0)total+=delta;
  if(i===20)console.log(`20 sends sum=${total} batch=${after-batch}`);
 }
} catch(e){console.log('walk failed',String(e),log.all().slice(-10).map(r=>r.msg));await page?.screenshot({path:output+'-failed.png'});process.exitCode=1}
finally{clearTimeout(timer);await browser?.close();mock.server.closeAllConnections();mock.server.close()}
