#!/usr/bin/env python3
"""pyconsole 的负对照测试。

这个模块存在的唯一理由是「在 Windows 上不崩」，所以测试必须真的模拟
Windows 的非 UTF-8 控制台，而不是在 UTF-8 环境下声称通过。

两个独立故障点，分别有负对照：
  1. 子进程 print 中文 + 非 UTF-8 stdout → UnicodeEncodeError（不加固就该崩）
  2. 父进程 text=True 捕获子进程 UTF-8 输出 + 非 UTF-8 locale → UnicodeDecodeError
     或（真机 Python 3.13 实测）reader 线程静默吞掉错误、输出乱码残缺

第 2 条特别重要：只修第 1 条的人会以为问题解决了，其实父进程照样坏。
本项目已经踩过这个坑，测试要钉住它。
"""
import os
import subprocess
import sys
import tempfile
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import pyconsole  # noqa: E402

pyconsole.harden_stdio()

RESULTS = []


def check(name, ok, detail=''):
    RESULTS.append((name, ok, detail))
    print(f"{'PASS' if ok else 'FAIL'} {name}" + (f' — {detail}' if detail and not ok else ''))


CHILD_PRINTS_CHINESE = """
import sys
print('诊断：队列为空，无需投递')
sys.stderr.write('警告：状态未知\\n')
"""


def child_env(io_encoding):
    env = dict(os.environ)
    env['PYTHONIOENCODING'] = io_encoding
    return env


def run_child(script, io_encoding):
    """按指定编码跑子进程，返回 (returncode, stdout_bytes, stderr_bytes)。"""
    with tempfile.NamedTemporaryFile('w', suffix='.py', delete=False, encoding='utf-8') as f:
        f.write(script)
        path = f.name
    try:
        proc = subprocess.run(
            [sys.executable, path],
            capture_output=True,
            timeout=60,
            env=child_env(io_encoding),
        )
        return proc.returncode, proc.stdout, proc.stderr
    finally:
        os.unlink(path)


# ---- 1. 未加固时，非 UTF-8 stdout 下 print 中文确实会崩（证明问题真实存在）----
code, out, err = run_child(CHILD_PRINTS_CHINESE, 'cp1252')
crashed = code != 0 and b'UnicodeEncodeError' in err
check('baseline: unguarded Chinese print crashes under cp1252', crashed,
      f'rc={code} err={err[:120]!r}')

# ---- 2. 加固后同样的脚本不崩，且中文完整输出 ----
guarded = (
    "import sys\n"
    f"sys.path.insert(0, {str(Path(__file__).resolve().parent)!r})\n"
    "from pyconsole import harden_stdio\n"
    "harden_stdio()\n" + CHILD_PRINTS_CHINESE
)
code, out, err = run_child(guarded, 'cp1252')
decoded = out.decode('utf-8', 'replace')
check('harden_stdio keeps the child alive under cp1252', code == 0, f'rc={code} err={err[:200]!r}')
check('harden_stdio preserves the Chinese text losslessly', '诊断：队列为空，无需投递' in decoded,
      f'stdout={decoded!r}')

# ---- 3. 父进程侧：text=True 在非 UTF-8 locale 下解码 UTF-8 输出会崩 ----
# 直接验证 run_capture 不会崩，并且拿到的中文是完整的。
with tempfile.NamedTemporaryFile('w', suffix='.py', delete=False, encoding='utf-8') as f:
    f.write(guarded)
    child_path = f.name
try:
    # 负对照：用普通 subprocess.run 且强制按 cp1252 解码，必须坏。
    # 「坏」有两种形态，都算数：
    #   - 抛 UnicodeDecodeError（部分环境）
    #   - 不抛异常但输出静默损坏（真机 Python 3.13 实测：解码错误发生在
    #     reader 线程里被吞掉，run 正常返回，中文变成乱码残缺——比崩溃更隐蔽）
    try:
        cp = subprocess.run([sys.executable, child_path], capture_output=True, text=True,
                            encoding='cp1252', timeout=60, env=child_env('cp1252'))
        plain_broken = '诊断' not in cp.stdout
        plain_err = f'no exception; silent corruption in stdout: {cp.stdout[:40]!r}'
    except UnicodeDecodeError as e:
        plain_broken = True
        plain_err = str(e)
    check('baseline: naive text=True + non-UTF8 decode breaks on Chinese output',
          plain_broken, plain_err)

    # 正例：run_capture 显式 UTF-8，不崩且内容完整
    rc, stdout, stderr = pyconsole.run_capture_ok([sys.executable, child_path], timeout=60)
    check('run_capture decodes Chinese child output without crashing', rc == 0, f'rc={rc} err={stderr[:200]!r}')
    check('run_capture preserves the Chinese text', '诊断：队列为空，无需投递' in stdout, repr(stdout[:80]))
finally:
    os.unlink(child_path)

# ---- 4. run_capture 对非零退出不抛异常，并把 stderr 带回来 ----
# 子进程同样要加固：这个测试本身就是在非 UTF-8 控制台下跑的，
# 不加固的话子进程会先因 print 中文而崩，测到的就不是 run_capture 的行为了
# （这里踩过一次：用 -c 内联且不加固，结果测出的是环境而不是被测函数）。
FAILING = (
    "import sys\n"
    f"sys.path.insert(0, {str(Path(__file__).resolve().parent)!r})\n"
    "from pyconsole import harden_stdio\n"
    "harden_stdio()\n"
    "print('输出')\n"
    "sys.stderr.write('错误：找不到文件\\n')\n"
    "sys.exit(3)\n"
)
with tempfile.NamedTemporaryFile('w', suffix='.py', delete=False, encoding='utf-8') as f:
    f.write(FAILING)
    failing_path = f.name
try:
    rc, stdout, stderr = pyconsole.run_capture_ok([sys.executable, failing_path], timeout=60)
finally:
    os.unlink(failing_path)
check('run_capture_ok returns the exit code instead of raising', rc == 3, f'rc={rc}')
check('run_capture_ok keeps stderr for diagnosis', '错误：找不到文件' in stderr, repr(stderr[:80]))

# ---- 5. harden_stdio 在流不支持 reconfigure 时不得抛异常 ----
class NoReconfigure:
    def write(self, s):
        pass

original_out = sys.stdout
try:
    sys.stdout = NoReconfigure()
    try:
        pyconsole.harden_stdio()
        safe = True
        err_detail = ''
    except Exception as e:  # noqa: BLE001 - 这里就是要证明不抛任何异常
        safe = False
        err_detail = f'{type(e).__name__}: {e}'
finally:
    sys.stdout = original_out
check('harden_stdio never raises on a stream without reconfigure', safe, err_detail)

fails = [r for r in RESULTS if not r[1]]
print(f"\nSUMMARY PASS={len(RESULTS) - len(fails)} FAIL={len(fails)}")
sys.exit(1 if fails else 0)
