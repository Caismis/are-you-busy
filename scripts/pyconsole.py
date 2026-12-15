#!/usr/bin/env python3
"""pyconsole — 让带中文输出的 Python 脚本在 Windows 上也能跑。

背景：这个仓库的验证脚本大量打印中文诊断（报错必须说清哪里坏了）。
Linux/CI 的 locale 是 UTF-8，一切正常；但 Windows 的控制台默认代码页是
cp936/cp1252 之类，此时有两种独立的炸法，必须分别处理：

1. **子进程自己炸**：脚本 print 中文时，stdout 按 cp1252 编码，
   直接 UnicodeEncodeError。修法是 reconfigure stdout/stderr 为 UTF-8。
2. **父进程炸**：父脚本用 `subprocess.run(..., text=True)` 捕获子进程输出时，
   按父进程的 locale 编码解码。子进程哪怕已经输出 UTF-8，父进程按 cp1252
   解码仍会 UnicodeDecodeError。修法是捕获时显式传 encoding="utf-8"。

只修第 1 条会留下第 2 条——这正是本项目踩过的坑：单独加
`sys.stdout.reconfigure()` 看起来解决了，但父脚本捕获子进程输出时照样崩。

用法（脚本开头）：
    from pyconsole import harden_stdio, run_capture
    harden_stdio()          # 修子进程侧
    out = run_capture([...]) # 修父进程侧，别自己写 subprocess.run(text=True)
"""
import subprocess
import sys

__all__ = ['harden_stdio', 'run_capture', 'run_capture_ok']


def harden_stdio() -> None:
    """把 stdout/stderr 切到 UTF-8，并对无法编码的字符用 backslashreplace 兜底。

    在 stdout 已被重定向到文件或管道时同样有效（那才是最常见的炸法：
    输出被 CI 或测试 harness 捕获，编码变成 locale 的）。
    从不抛异常——一个诊断脚本不该因为设置输出编码而崩。
    """
    for stream in (sys.stdout, sys.stderr):
        reconfigure = getattr(stream, 'reconfigure', None)
        if reconfigure is None:
            continue
        try:
            reconfigure(encoding='utf-8', errors='backslashreplace')
        except (ValueError, OSError):
            # 流不支持重配置（比如被替换成 StringIO）：保持原样，不阻断脚本。
            pass


def run_capture(argv, timeout=60, check=False, cwd=None):
    """跑子进程并按 UTF-8 解码，避免父进程侧的 locale 解码崩溃。

    返回 subprocess.CompletedProcess，.stdout/.stderr 是 str。
    与 subprocess.run(text=True) 的差别只有两处：显式 UTF-8、以及子进程侧
    强制 PYTHONIOENCODING=utf-8（当子进程也是 Python 时）。

    不用 errors='replace'：诊断输出被悄悄替换成 U+FFFD 会让报错读不懂，
    backslashreplace 至少保留可见的 \\uXXXX 原文。
    """
    import os

    env = dict(os.environ)
    # 子进程若是 Python，强制它用 UTF-8 输出；非 Python 子进程忽略这个变量。
    env.setdefault('PYTHONIOENCODING', 'utf-8')
    return subprocess.run(
        argv,
        capture_output=True,
        text=True,
        encoding='utf-8',
        errors='backslashreplace',
        timeout=timeout,
        check=check,
        cwd=cwd,
        env=env,
    )


def run_capture_ok(argv, timeout=60, cwd=None) -> tuple:
    """run_capture 的便捷版：返回 (returncode, stdout, stderr)，不因非零退出抛异常。"""
    proc = run_capture(argv, timeout=timeout, cwd=cwd)
    return proc.returncode, proc.stdout, proc.stderr
