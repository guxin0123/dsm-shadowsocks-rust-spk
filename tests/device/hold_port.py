#!/usr/bin/env python3
"""Hold a TCP/UDP port briefly to provoke a real ssserver bind failure."""

import os
from pathlib import Path
import socket
import sys
import time

port = int(sys.argv[1])
pid_file = Path(sys.argv[2])
tcp = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
tcp.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
tcp.bind(("0.0.0.0", port))
tcp.listen(5)
udp = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
udp.bind(("0.0.0.0", port))
pid_file.write_text(str(os.getpid()))
try:
    time.sleep(300)
finally:
    tcp.close()
    udp.close()
