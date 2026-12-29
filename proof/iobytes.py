import ctypes as c,sys
k=c.WinDLL('kernel32',use_last_error=True)
k.OpenProcess.restype=c.c_void_p
h=c.c_void_p(k.OpenProcess(0x1000,0,int(sys.argv[1])))
a=(c.c_ulonglong*6)()
if not h or not k.GetProcessIoCounters(h,c.byref(a)):raise c.WinError(c.get_last_error())
print(a[3])
