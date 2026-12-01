#!/bin/sh
exec /var/packages/frpcmgr/target/bin/frpcmgr-server \
    --cgi \
    --socket /var/packages/frpcmgr/var/frpcmgr.sock
