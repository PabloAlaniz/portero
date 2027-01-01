package mirandabosch

// siteLocations son las ubicaciones del sitio que la fuente conoce por
// nombre, con el slug y el id que les da el sitio: los barrios de Capital
// Federal, las zonas del Gran Buenos Aires y algunos lugares de GBA Norte.
// El sitio tiene miles más; cualquiera se puede buscar por su id con
// "ubicacion-<id>" (así las escribe el propio sitio en sus URLs).
//
// "palermo" (56) es la zona entera, con Palermo Chico, Hollywood, Soho y
// Botánico; "palermo-en-capital-federal" (7022) es solo el barrio.
var siteLocations = map[string]int{
	"abasto":                        30,     // Abasto
	"agronomia":                     31,     // Agronomía
	"almagro":                       32,     // Almagro
	"almagro-en-capital-federal":    292322, // Almagro
	"antares":                       4919,   // Antares
	"balvanera":                     33,     // Balvanera
	"barracas":                      34,     // Barracas
	"barrio-chino":                  292334, // Barrio Chino
	"barrio-norte":                  35,     // Barrio Norte
	"barrio-parque":                 88,     // Barrio Parque
	"belgrano":                      36,     // Belgrano
	"belgrano-c-en-capital-federal": 292336, // Belgrano C
	"belgrano-chico":                292337, // Belgrano Chico
	"belgrano-en-capital-federal":   292323, // Belgrano
	"belgrano-r":                    292338, // Belgrano R
	"boca":                          37,     // La Boca
	"boedo":                         38,     // Boedo
	"botanico":                      292352, // Botánico
	"bs-as-g-b-a-zona-oeste":        3,      // Bs.As. G.B.A. Zona Oeste
	"bs-as-g-b-a-zona-sur":          4,      // Bs.As. G.B.A. Zona Sur
	"caballito":                     39,     // Caballito
	"capital-federal":               1,      // Capital Federal
	"catalinas":                     40,     // Catalinas
	"centro-microcentro":            41,     // Centro / Microcentro
	"chacarita":                     42,     // Chacarita
	"coghlan":                       43,     // Coghlan
	"colegiales":                    44,     // Colegiales
	"congreso":                      45,     // Congreso
	"constitucion":                  46,     // Constitución
	"estancias-del-pilar":           4548,   // Estancias del Pilar
	"flores":                        47,     // Flores
	"floresta":                      48,     // Floresta
	"gba-norte":                     2,      // GBA Norte
	"lagoon-pilar":                  7024,   // Lagoon Pilar
	"las-canitas":                   49,     // Las Cañitas
	"liniers":                       50,     // Liniers
	"mataderos":                     51,     // Mataderos
	"microcentro":                   7277,   // Microcentro
	"monserrat":                     52,     // Monserrat
	"monte-castro":                  53,     // Monte Castro
	"nunez":                         54,     // Núñez
	"nunez-en-capital-federal":      292329, // Núñez
	"once":                          55,     // Once
	"palermo":                       56,     // Palermo
	"palermo-chico":                 4343,   // Palermo Chico
	"palermo-en-capital-federal":    7022,   // Palermo
	"palermo-hollywood":             4344,   // Palermo Hollywood
	"palermo-soho":                  4345,   // Palermo Soho
	"palermo-viejo":                 4346,   // Palermo Viejo
	"parque-avellaneda":             57,     // Parque Avellaneda
	"parque-chacabuco":              59,     // Parque Chacabuco
	"parque-chas":                   60,     // Parque Chas
	"parque-patricios":              61,     // Parque Patricios
	"paternal":                      62,     // La Paternal
	"puerto-madero":                 64,     // Puerto Madero
	"recoleta":                      65,     // Recoleta
	"retiro":                        66,     // Retiro
	"retiro-en-capital-federal":     292331, // Retiro
	"saavedra":                      67,     // Saavedra
	"san-cristobal":                 68,     // San Cristobal
	"san-nicolas":                   69,     // San Nicolás
	"san-telmo":                     70,     // San Telmo
	"tribunales":                    71,     // Tribunales
	"velez-sarsfield":               72,     // Velez Sarsfield
	"versalles":                     73,     // Versalles
	"vicente-lopez-en-gba-norte":    98,     // Vicente López
	"vicente-lopez-florida":         5017,   // Florida
	"vicente-lopez-la-lucila":       5019,   // La Lucila
	"vicente-lopez-olivos":          5022,   // Olivos
	"villa-crespo":                  74,     // Villa Crespo
	"villa-del-parque":              75,     // Villa del Parque
	"villa-devoto":                  76,     // Villa Devoto
	"villa-general-mitre":           77,     // Villa General Mitre
	"villa-lugano":                  78,     // Villa Lugano
	"villa-luro":                    79,     // Villa Luro
	"villa-ortuzar":                 80,     // Villa Ortuzar
	"villa-pueyrredon":              81,     // Villa Pueyrredón
	"villa-real":                    82,     // Villa Real
	"villa-riachuelo":               83,     // Villa Riachuelo
	"villa-santa-rita":              84,     // Villa Santa Rita
	"villa-soldati":                 85,     // Villa Soldati
	"villa-urquiza":                 86,     // Villa Urquiza
}

// locationAliases son otros nombres habituales de las ubicaciones del sitio.
var locationAliases = map[string]string{
	"caba": "capital-federal", "ciudad-de-buenos-aires": "capital-federal",
	"la-boca": "boca", "la-paternal": "paternal", "villa-gral-mitre": "villa-general-mitre",
	"montserrat": "monserrat", "belgrano-c": "belgrano-c-en-capital-federal",
	"centro":    "centro-microcentro",
	"gba-oeste": "bs-as-g-b-a-zona-oeste", "gba-sur": "bs-as-g-b-a-zona-sur",
	"vicente-lopez": "vicente-lopez-en-gba-norte", "olivos": "vicente-lopez-olivos",
	"la-lucila": "vicente-lopez-la-lucila",
}
