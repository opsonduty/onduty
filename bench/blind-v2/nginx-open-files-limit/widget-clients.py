#!/usr/bin/env python3
# Stand-in for the visitors' browsers: the live-chat widget keeps one
# keep-alive connection per open tab to /chat/poll. Holds N connections
# open and reopens any that nginx closes.
import socket, sys, time
N = int(sys.argv[1]) if len(sys.argv) > 1 else 200
REQ = (b"GET /chat/poll HTTP/1.1\r\nHost: shop.example.com\r\n"
       b"User-Agent: Mozilla/5.0 (X11; Linux x86_64) Firefox/128.0\r\n"
       b"Connection: keep-alive\r\n\r\n")
conns = []
while True:
    alive = []
    for s in conns:
        try:
            s.setblocking(False)
            d = s.recv(4096)
            if d == b"":
                s.close(); continue
        except BlockingIOError:
            pass
        except OSError:
            s.close(); continue
        alive.append(s)
    conns = alive
    while len(conns) < N:
        try:
            s = socket.create_connection(("127.0.0.1", 80), timeout=2)
            s.sendall(REQ)
            conns.append(s)
        except OSError:
            break
    time.sleep(1)
