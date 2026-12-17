"""Chromium OPFS tests. Only the local web modules and an ephemeral browser profile are used."""
from functools import partial
from http.server import SimpleHTTPRequestHandler, ThreadingHTTPServer
import os
from pathlib import Path
from threading import Thread

from playwright.sync_api import sync_playwright

root = Path(__file__).resolve().parents[1] / 'web'
with ThreadingHTTPServer(('127.0.0.1', 0), partial(SimpleHTTPRequestHandler, directory=root)) as http:
    Thread(target=http.serve_forever, daemon=True).start()
    try:
        with sync_playwright() as pw:
            browser = pw.chromium.launch(executable_path=os.environ.get('CHROME', '/usr/bin/google-chrome'))
            page = browser.new_page()
            page.goto(f'http://127.0.0.1:{http.server_port}/js/fm/integrity.js')
            result = page.evaluate("""async () => {
                const {LocalFS} = await import('/js/fm/local-fs.js');
                const {Transfer, planCopy} = await import('/js/fm/transfer.js');
                const root = await navigator.storage.getDirectory();
                const fs = new LocalFS();
                fs.roots = [{id:'root', handle:root}];
                await fs.mkdir('root','d');
                await fs.write('root/d','x',new Blob(['XX']));
                const source = {
                    kind: 'remote', join:(p,n)=>p+'/'+n, mkdir:async()=>false,
                    tree:async()=>[{rel:'x',size:5,dir:false,mtime:10}],
                    read: async (_,n)=>({stream:new Blob(['ABCDE'.slice(n)]).stream()}),
                };
                async function copy(choice) {
                    const tr = new Transfer('test');
                    tr.choice=choice;
                    await tr.run(await planCopy(source,[{name:'d',path:'d',dir:true}],fs,'root'));
                    return [tr.ok,tr.skipped,tr.failed.length,await (await fs.read('root/d/x')).blob.text()];
                }
                const skip = await copy('skipAll'), mismatch = await copy('resumeAll');
                await fs.write('root/d','x',new Blob(['AB']));
                const resume = await copy('resumeAll');
                let preserved = false;
                try { await fs.remove({path:'root/d'},{recursive:false}); }
                catch (e) { preserved = e.name === 'InvalidModificationError'; }
                return [skip,mismatch,resume,preserved];
            }""")
            assert result == [[0, 1, 0, 'XX'], [0, 0, 1, 'XX'], [1, 0, 0, 'ABCDE'], True], result
            print('Chromium OPFS checks passed', result)
            browser.close()
    finally:
        http.shutdown()
