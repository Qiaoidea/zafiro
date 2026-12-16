    location = /devices/ { return 302 https://device.qiaoidea.site/devices/; }
    location ^~ /devices/register/ {
        client_max_body_size 4k;
        proxy_pass http://127.0.0.1:18793;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_set_header Host $host;
        proxy_read_timeout 75s;
    }
