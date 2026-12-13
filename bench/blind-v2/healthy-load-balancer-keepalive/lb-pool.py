#!/usr/bin/env python3
# Stand-in for the provider's load balancers (10.20.0.5 and 10.20.0.6) in
# front of this web server: each keeps a pool of keep-alive connections
# open and sends the visitors' requests over them with X-Forwarded-For,
# plus a health check on a new connection every 2 seconds.
import random, socket, time
LBS = ["10.20.0.5", "10.20.0.6"]
POOL = 80
PATHS = ["/", "/products", "/products/blue-mug", "/cart", "/about", "/static/site.css", "/static/logo.png"]
rnd = random.Random(7)
pools = {lb: [] for lb in LBS}

def connect(lb):
    s = socket.socket()
    s.bind((lb, 0))
    s.settimeout(3)
    s.connect(("127.0.0.1", 80))
    return s

def request(s, path, xff):
    s.sendall(("GET %s HTTP/1.1\r\nHost: shop.example.com\r\nX-Forwarded-For: %s\r\n"
               "User-Agent: Mozilla/5.0 (Windows NT 10.0; Win64; x64)\r\n"
               "Connection: keep-alive\r\n\r\n" % (path, xff)).encode())
    data = b""
    while b"\r\n\r\n" not in data:
        chunk = s.recv(4096)
        if not chunk:
            raise OSError("closed")
        data += chunk
    head, _, body = data.partition(b"\r\n\r\n")
    n = 0
    for line in head.split(b"\r\n"):
        if line.lower().startswith(b"content-length:"):
            n = int(line.split(b":")[1])
    while len(body) < n:
        body += s.recv(4096)

last_hc = 0
while True:
    for lb in LBS:
        while len(pools[lb]) < POOL:
            try:
                pools[lb].append(connect(lb))
            except OSError:
                break
        # a few visitor requests per round, spread over the pool
        for _ in range(6):
            if not pools[lb]:
                break
            s = rnd.choice(pools[lb])
            xff = "%s.%d" % (rnd.choice(["203.0.113", "198.51.100", "192.0.2"]), rnd.randint(1, 254))
            try:
                request(s, rnd.choice(PATHS), xff)
            except OSError:
                pools[lb].remove(s)
                s.close()
    if time.time() - last_hc >= 2:
        last_hc = time.time()
        for lb in LBS:
            try:
                s = connect(lb)
                s.sendall(b"GET /healthz HTTP/1.1\r\nHost: shop.example.com\r\nConnection: close\r\n\r\n")
                s.recv(4096)
                s.close()
            except OSError:
                pass
    time.sleep(1)
