# EPS, video demo: textul pentru vocea din off (română)

Citește fiecare bloc peste scena lui. Orele de început sunt cele din `demo-out/rough-cut.mp4` (`demo-out/timeline.txt`). Cifrele sunt cele de pe `/scale`, cu etichetele lor: **Măsurat** (k6 pe un singur pod), **Simulat** (repetiția din producție), **Calculat** (socotit pornind de la cifrele măsurate). Numele de companii, evenimente și persoane rămân netraduse.

## 0:00 · Deschidere (19 s)

Astăzi, un bilet NIBIRU e un PDF pe nume. Nu-l poți da unui prieten, speculanții vând copii, iar ziua în care se pun biletele în vânzare e o cursă de refresh. Ăsta e EPS: o platformă de ticketing pe care o poate folosi orice organizator, iar NIBIRU e primul dintre ei. Tot ce vedeți rulează pe prototipul live, cu date de test și plăți simulate.

## 0:19 · Actul 1: un organizator își face festivalul cu AI (38 s)

Un organizator nou scrie o singură frază. Claude pregătește evenimentul, categoriile de bilete, prețurile și un magazin pe tema festivalului, dar doar ca ciornă: nimic nu apare public până nu verifică un om. Am tăiat din așteptare, iar cronometrul de pe ecran arată cât. O mică modificare în editor, publicăm, și magazinul e live, în română și în engleză. Prețul afișat e prețul final, deci la plată nu apare niciun comision în plus.

## 0:57 · Actul 2: ziua vânzării (62 s)

Ziua în care se pun biletele în vânzare e momentul în care, de obicei, totul cade. Aici facem o repetiție pe sistemul real, în producție: o mie de fani simulați, o sută de boți, iar în primele patruzeci și cinci de secunde procesatorul de plăți A e oprit. Fanii stau la o coadă corectă, cu permise semnate, așa că nimeni nu trece în față. Fanul ăsta își așteaptă rândul, intră și plătește. Când procesatorul A pică, panoul arată problema, iar plățile se mută singure pe procesatorul B. În repetiția completă, nouăzeci și șapte la sută dintre comenzile la care s-a apăsat „Plătește” au trecut. Boții sunt prinși, fanii reali nu. Iar când cineva cumpără prin linkul și codul unui influencer, clasamentul organizatorului se schimbă într-o secundă.

## 1:59 · Actul 3: seara fanului (86 s)

Pentru fan, asistentul AI transformă „un weekend pentru patru” într-un coș, doar cu prețuri reale. Prietenii cumpără împreună și fiecare își plătește partea dintr-un link. Dacă cineva nu plătește la timp, locul lui se pune din nou în vânzare și nimeni nu plătește în locul lui. Biletul e un cod care se schimbă mereu, așa că o captură de ecran nu ajută la nimic. Nu mai poți ajunge? Îl revinzi direct în EPS, la prețul de pe bilet. În momentul în care se vinde, codul vechi nu mai trece de poartă, iar cumpărătorul primește unul nou, valid. Fără speculanți, fără copii.

## 3:25 · Mai mult decât atât: de ce ar trece organizatorii la EPS (41 s)

Pe lângă toate astea: upgrade la care plătești doar diferența, magazine pentru parteneri, cu cod de acces, din aceeași capacitate, webhook-uri semnate și un marketplace cu evenimentele tuturor organizatorilor. Și pentru că următorul cumpărător de bilete s-ar putea să fie un asistent AI, EPS vorbește MCP: asistentul găsește evenimentul și îi trimite fanului un coș în magazinul organizatorului.

## 4:06 · Cât duce (37 s)

Măsurat pe un singur pod: sala de așteptare a dus trei sute de cereri pe secundă, fără nicio eroare. Cu procesatorul A oprit în timpul testului, toate cele nouă sute una de comenzi au fost plătite, niciuna de două ori. Nu am rulat o sută de mii de clienți. Calculat din aceste cifre, primele limite sunt Redis și Postgres, iar la un ritm sigur, coada de o sută de mii de fani se golește în vreo treisprezece minute.

## 4:43 · Final (12 s)

Construit în patruzeci și opt de ore, de un singur om și o echipă de agenți AI, cu fiecare pas pus la încercare înainte să ajungă în producție. EPS: deschis pentru orice organizator, corect cu fiecare fan.
